#!/usr/bin/env python3
"""独立的 K3s 配置、安装、状态和卸载工具。仅使用 Python 标准库和 kubectl。"""
import argparse
import base64
import curses
from datetime import date, datetime, timezone
from decimal import Decimal, InvalidOperation
import getpass
import hashlib
import hmac
import io
import importlib.util
from functools import lru_cache
from contextlib import redirect_stdout
from datetime import date
import json
import os
from pathlib import Path
import re
import secrets
import stat
import subprocess
import sys
import urllib.request
import urllib.error
import xml.etree.ElementTree as ET
import tempfile
from urllib.parse import parse_qs, quote, unquote, urlsplit, urlunsplit

TEMPLATES = Path(__file__).resolve().parent
OWNER = 'analytics-site/install-id'
TEMP_BUDGET = 'analytics-site/temporary-resource-budget-v1'
EMBED_LOCKS = ('ANALYTICS_EMBED_SKEY_SECRET', 'ANALYTICS_EMBED_PARENT_ORIGIN')
CONFIG_LOCK_KEY = 'ANALYTICS_CONFIG_LOCKED'
HOST_PATH = '/data/analytics-site'
FILES = ('settings.yaml', 'redis-rendered.yaml', 'app.yaml')
REDIS_IMAGE = 'docker.io/library/redis@sha256:6ab0b6e7381779332f97b8ca76193e45b0756f38d4c0dcda72dbb3c32061ab99'


class ConfigError(Exception):
    pass


def fail(message):
    raise ConfigError(message)


def label(value):
    if not re.fullmatch(r'[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?', value):
        fail('名称不符合 Kubernetes DNS label 要求')
    return value


@lru_cache(maxsize=1)
def terminal_ui():
    if os.environ.get('ANALYTICS_INSTALLER_BASIC_TUI') == '1':
        return None
    spec=importlib.util.spec_from_file_location('installer_tui',TEMPLATES/'installer_tui.py')
    if spec is None or spec.loader is None:
        return None
    try:
        module=importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        return module
    except (ImportError,FileNotFoundError):
        return None


def use_terminal_ui():
    return sys.stdin.isatty() and sys.stdout.isatty() and os.environ.get('TERM') not in ('', 'dumb', None)


def ask(prompt, default='', secret=False):
    text = f'{prompt} [留空保留]：' if secret and default else f'{prompt} [{default}]：' if default else prompt+'：'
    ui=terminal_ui() if use_terminal_ui() else None
    if ui:
        value=ui.read_value((f'{prompt} [留空保留]：' if secret and default else prompt+'：'),default,secret)
    else:
        value=getpass.getpass(text) if secret else input(text)
    result=value.strip() or default
    if any(ord(x) < 32 for x in result) or len(result) > 8192:
        fail('输入包含控制字符或过长')
    return result


def run(context, namespace, *subcommand, description, stdin=None):
    cmd = ['kubectl', '--context', context, '--namespace', namespace, *subcommand]
    try:
        p = subprocess.run(cmd, input=stdin, text=True, capture_output=True, timeout=155, check=False)
    except subprocess.TimeoutExpired:
        fail(f'kubectl {description} 超时；先检查状态再重试')
    if p.returncode:
        if subcommand and subcommand[0]=='apply' and re.search(r'\bapply failed with \d+ conflicts?\b',p.stderr,re.I):
            # 只展示已知的非敏感字段名，禁止透传可能包含 Secret 的服务端响应。
            public_fields=('ANALYTICS_INSECURE_HTTP','ANALYTICS_PG_MAINTENANCE_ENABLED')
            fields=[key for key in public_fields if re.search(r'\.data\.'+key+r'\b',p.stderr)]
            suffix='：'+'、'.join(fields) if fields else ''
            fail(f'kubectl {description} 失败：Kubernetes 字段归属冲突{suffix}。请核对线上设置和安装配置；未强制覆盖。')
        # 不打印可能回显配置/Secret 的命令或响应。
        fail(f'kubectl {description} 失败（退出码 {p.returncode}）；请检查目标上下文、权限或事件')
    return p.stdout


def get(context, ns, *what, missing=False):
    args = [*what, '-o', 'json', '--request-timeout=15s']
    if missing:
        args.append('--ignore-not-found')
    raw = run(context, ns, 'get', *args, description='读取 '+what[0])
    return json.loads(raw) if raw.strip() else None


def choose(title, options, default=0, header=''):
    """菜单在终端用方向键；无 TTY 时保留编号输入，兼容自动化。"""
    keys = [key for key, _ in options]
    if use_terminal_ui():
        ui=terminal_ui()
        if ui: return ui.select(title,options,default,header)
        def read(win):
            pos = default
            while True:
                win.erase()
                height, width = win.getmaxyx()
                lines = [title, '↑ ↓ 选择 · Enter 确认 · Esc 返回'] + header.splitlines()
                top = min(len(lines)+1, max(2,height-4))
                span = max(1,height-top-1)
                offset = max(0,pos-span+1)
                def draw(row, text, attr=0):
                    try: win.addnstr(row,0,text,max(0,width-1),attr)
                    except curses.error: pass
                for row, text in enumerate(lines[:top]): draw(row,text)
                for row, (_, text) in enumerate(options[offset:offset+span], top):
                    index = row-top+offset
                    draw(row,('› ' if index==pos else '  ')+text,curses.A_REVERSE if index==pos else 0)
                win.refresh()
                key=win.get_wch()
                if key==curses.KEY_UP: pos=(pos-1)%len(options)
                elif key==curses.KEY_DOWN: pos=(pos+1)%len(options)
                elif key in ('\n','\r',curses.KEY_ENTER): return keys[pos]
                elif key=='\x1b': return None
        try:
            return curses.wrapper(read)
        except curses.error:
            pass
    if header: print(header,end='')
    for key,text in options: print(f'{key}. {text}')
    result=ask(title,keys[default])
    if result not in keys: fail('选项无效')
    return result


def discover(ctx, ns):
    services = get(ctx, ns, 'services')['items']
    by_name = {item['metadata']['name']: item for item in services}
    app = get(ctx, ns, 'deployment', 'new-api', missing=True)
    refs = {}
    if app:
        containers = app['spec']['template']['spec']['containers']
        container = next((v for v in containers if v['name']=='new-api'), containers[0])
        wanted = ('SQL_DSN','LOG_SQL_DSN','REDIS_CONN_STRING','REDIS_URL')
        # Only reference named configuration of this workload, not all namespace Secrets.
        for source in container.get('envFrom', []):
            if source.get('prefix'): continue
            for kind in ('configMapRef','secretRef'):
                ref=source.get(kind,{})
                if ref.get('name'):
                    refs.setdefault('sources',[]).append(('secret' if kind=='secretRef' else 'configmap',ref['name']))
        for entry in container.get('env', []):
            key=entry['name']
            if key not in wanted: continue
            refs.setdefault('explicit',{})[key]=entry
    return by_name,refs


def discovered_connections(ctx,ns,refs,wanted=('SQL_DSN','LOG_SQL_DSN','REDIS_CONN_STRING','REDIS_URL')):
    values={}
    objects={}
    def lookup(kind,name,key):
        identity=(kind,name)
        if identity not in objects:
            objects[identity]=get(ctx,ns,kind,label(name),missing=True) or {}
        raw=objects[identity].get('data',{}).get(key,'')
        return base64.b64decode(raw,validate=True).decode() if kind=='secret' and raw else raw
    for kind,name in refs.get('sources',[]):
        for key in wanted:
            value=lookup(kind,name,key)
            if value: values[key]=value
    for key,entry in refs.get('explicit',{}).items():
        if key not in wanted: continue
        v=entry.get('valueFrom',{})
        if 'value' in entry: values[key]=entry['value']
        elif 'secretKeyRef' in v: values[key]=lookup('secret',v['secretKeyRef']['name'],v['secretKeyRef']['key'])
        elif 'configMapKeyRef' in v: values[key]=lookup('configmap',v['configMapKeyRef']['name'],v['configMapKeyRef']['key'])
        else: values.pop(key,None)
    return {key:value for key,value in values.items() if value and not any(ord(c)<32 for c in value)}


def service_ports(obj):
    return sorted({p['port'] for p in (obj or {}).get('spec',{}).get('ports',[]) if p.get('protocol','TCP')=='TCP' and isinstance(p.get('port'),int) and p['port']>0})


def service_match(host, name, ns):
    host=(host or '').lower().rstrip('.')
    return host in (name,name+'.'+ns,name+'.'+ns+'.svc') or host.startswith(name+'.'+ns+'.svc.')


def namespace_uid(context, ns):
    return get(context, ns, 'namespace', ns)['metadata']['uid']


def private_dir(path):
    path = path.expanduser()
    if path.is_symlink():
        fail('配置目录不能是符号链接')
    path = path.resolve()
    if any((parent / '.git').exists() for parent in (path, *path.parents)):
        fail('请把部署配置存到 Git 仓库外')
    path.mkdir(mode=0o700, exist_ok=True)
    if not path.is_dir() or stat.S_IMODE(path.stat().st_mode) != 0o700:
        fail('配置目录必须是权限 0700 的私密目录')
    return path


def private_read(path):
    st = path.lstat()
    if not stat.S_ISREG(st.st_mode) or stat.S_IMODE(st.st_mode) != 0o600:
        fail(f'{path.name} 必须是权限 0600 的普通文件')
    return path.read_bytes()


def private_write(path, content):
    if path.exists() or path.is_symlink():
        private_read(path)
    temp = path.with_name('.'+path.name+'.'+secrets.token_hex(6))
    try:
        with os.fdopen(os.open(temp, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600), 'wb') as file:
            file.write(content)
            file.flush()
            os.fsync(file.fileno())
        os.replace(temp, path)
    finally:
        temp.unlink(missing_ok=True)


def digest(data):
    return hashlib.sha256(data).hexdigest()


def pinned_image(value):
    if not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9._:/-]*@sha256:[a-f0-9]{64}', value) or value.startswith('registry.example.invalid/'):
        fail('镜像必须是目标节点可拉取的实际仓库地址和 sha256 摘要')
    return value


def tagged_image(value):
    repository, sep, tag=value.rpartition(':')
    if (not sep or not re.fullmatch(r'[a-z0-9][a-z0-9._:/-]*',repository)
            or not re.fullmatch(r'[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}',tag)
            or tag.lower() in ('latest','replace-me') or repository.startswith('registry.example.invalid/')
            or ':' in repository.rsplit('/',1)[-1] or any(part in ('','.','..') for part in repository.split('/'))):
        fail('请输入实际发布的明确版本标签（例如 registry/team/analytics-site:v0.1.0），不要使用 latest；也支持完整 sha256 摘要')
    return value


def analytics_image(value):
    return pinned_image(value) if '@' in value else tagged_image(value)


def image_version(image):
    reference, _, sha = image.partition('@')
    _, _, tag = reference.rsplit('/', 1)[-1].partition(':')
    if tag:
        return tag
    return f'未记录版本号（{sha[:19]}…）' if sha else '未设置'



def image_registry(repository):
    host, slash, _ = repository.partition('/')
    if not slash or ('.' not in host and ':' not in host and host!='localhost'):
        return 'docker.io'
    return host.lower()


def pull_secret_suggestion(ctx, ns, registry):
    try:
        deployment=get(ctx,ns,'deployment','new-api',missing=True)
        pod=(deployment or {}).get('spec',{}).get('template',{}).get('spec',{})
        if not any(image_registry(c.get('image',''))==registry for c in pod.get('containers',[])):
            return ''
        refs=pod.get('imagePullSecrets',[])
        if not refs:
            sa=get(ctx,ns,'serviceaccount',pod.get('serviceAccountName','default'),missing=True)
            refs=(sa or {}).get('imagePullSecrets',[])
        if len(refs)==1:
            return label(refs[0]['name'])
    except (ConfigError,KeyError,TypeError,ValueError):
        # A restricted installer can still explicitly provide a known Secret.
        pass
    return ''


def registry_auth(ctx, ns, pull, registry):
    obj=get(ctx,ns,'secret',pull)
    if not obj or obj.get('type')!='kubernetes.io/dockerconfigjson':
        fail('所选 Secret 不是 kubernetes.io/dockerconfigjson 类型')
    try:
        cfg=json.loads(base64.b64decode(obj['data']['.dockerconfigjson'],validate=True))
        entries=[v for k,v in cfg.get('auths',{}).items()
                 if urlsplit(k if '://' in k else 'https://'+k).netloc.lower()==registry]
    except (KeyError,ValueError,TypeError,AttributeError):
        fail('镜像 Secret 缺少有效的仓库登录信息')
    if len(entries)!=1 or not isinstance(entries[0],dict):
        fail('镜像 Secret 没有与目标仓库精确匹配的唯一登录信息')
    allowed={'auth','username','password','identitytoken','registrytoken'}
    auth={k:v for k,v in entries[0].items() if k in allowed and isinstance(v,str) and v}
    if not (auth.keys() & {'auth','password','identitytoken','registrytoken'}):
        fail('镜像 Secret 中的目标仓库没有可用凭据')
    # 不复制其他仓库凭据、外部 credential helper 或用户配置。
    return {'auths':{registry:auth}}


def resolve_image(value, ctx, ns, pull):
    if '@' in value:
        return pinned_image(value)
    value=tagged_image(value)
    repository=value.rpartition(':')[0]
    registry=image_registry(repository)
    cfg=registry_auth(ctx,ns,pull,registry) if pull else {'auths':{}}
    # 将必要凭据限在进程私有的临时目录；不修改当前 Docker 登录，不下载镜像层。
    with tempfile.TemporaryDirectory(prefix='analytics-registry-') as directory:
        private_write(Path(directory)/'config.json',json.dumps(cfg).encode())
        try:
            result=subprocess.run(['docker','--config',directory,'buildx','imagetools','inspect',value,'--format','{{.Manifest.Digest}}'],
                                  text=True,capture_output=True,timeout=30,check=False)
        except FileNotFoundError:
            fail('查标签需要本机 Docker Buildx；也可直接填写已核实的镜像摘要')
        except subprocess.TimeoutExpired:
            fail('读取仓库清单超时，请检查本机到镜像仓库的网络')
    if result.returncode:
        error=result.stderr.lower()
        if any(x in error for x in ('not a docker command','unknown command','unknown flag','not installed')):
            fail('可选摘要查询不可用；返回后选择直接使用版本标签，不需要 Docker Buildx')
        if any(x in error for x in ('unauthorized','denied','401','403')):
            fail('仓库拒绝读取该镜像清单，请检查拉取 Secret 权限')
        if 'manifest unknown' in error or 'name unknown' in error or '404 not found' in error:
            fail('仓库未找到该镜像或标签，请核对镜像发布路径')
        fail('无法读取仓库清单，请检查 Docker Buildx、仓库网络与 TLS，或手工填写已核实摘要')
    sha=result.stdout.strip()
    if not re.fullmatch(r'sha256:[a-f0-9]{64}',sha):
        fail('仓库未返回可识别的镜像摘要')
    return pinned_image(value+'@'+sha)

def internal_pg_service(host, port, ctx, ns, services=None):
    # 只接受同 namespace 的 Service DNS，不把任意相似域名当作集群内地址。
    if not ctx or not ns or not host: return False
    service=host.split('.',1)[0]
    if host not in (f'{service}.{ns}.svc',f'{service}.{ns}.svc.cluster.local'):
        return False
    label(service)
    obj=(services or {}).get(service) or get(ctx,ns,'service',service,missing=True)
    spec=(obj or {}).get('spec',{})
    return spec.get('type') in ('ClusterIP','NodePort','LoadBalancer') and bool(spec.get('selector')) and port in service_ports(obj)


def validate_dsn(dsn, env, ctx=None, ns=None, services=None, *, allow_root=False):
    try:
        parsed = urlsplit(dsn)
        params = parse_qs(parsed.query, keep_blank_values=True, strict_parsing=True)
        modes = params.get('sslmode', [])
        mode = modes[0] if len(modes) == 1 else ''
        port = parsed.port or 5432
    except ValueError:
        fail('PG DSN 格式错误')
    if set(params) - {'sslmode', 'sslrootcert'} or any(len(v) != 1 for v in params.values()):
        fail('只接受 sslmode 和可选 sslrootcert，不允许在 DSN 参数覆盖连接目标或账号')
    if parsed.hostname and ',' in parsed.hostname:
        fail('PG DSN 只支持单个已核对主机')
    if parsed.scheme not in ('postgres', 'postgresql') or not all((parsed.hostname, parsed.username, parsed.password, parsed.path[1:])) or parsed.fragment or not 1<=port<=65535:
        fail('PG DSN 必须含主机、库名、用户名和密码')
    role=unquote(parsed.username)
    if role.lower() in ('root','postgres') and not (role=='root' and allow_root and internal_pg_service(parsed.hostname,port,ctx,ns,services)):
        fail('只有向导中经确认的同命名空间 PG Service 可共用 root 凭据')
    if mode=='disable' and 'sslrootcert' in params:
        fail('关闭 PG TLS 时不能同时指定 sslrootcert')
    if mode != 'verify-full' and not (mode=='disable' and (env=='mirror' or internal_pg_service(parsed.hostname,port,ctx,ns,services))):
        fail('仅已核对的同命名空间 PG Service 或隔离镜像可关闭 PG TLS；其他连接须用 verify-full')
    return dsn


def pg_target(dsn):
    value=urlsplit(dsn)
    return value.hostname, value.port or 5432, unquote(value.path)


def read_values(path, profile):
    data=private_read(path/'values.json')
    if digest(data)!=profile['values_sha256']:
        fail('本地配置状态已改动，拒绝操作目标')
    return json.loads(data)


def pg_settings(a, ctx, ns, env, previous, services=None, discovered=None):
    shared_root=False
    if a.pg_secret:
        sn = label(a.pg_secret)
        result = get(ctx, ns, 'secret', sn)
        try:
            dsn = base64.b64decode(result['data'][a.pg_secret_key], validate=True).decode()
        except (KeyError, ValueError, UnicodeError):
            fail('指定 PG Secret 不含有效连接串')
        print('已读取指定 Secret 的 DSN，不回显。该账号须经 DBA 核实确实只读。')
    elif previous and ask('保留已保存的 PG DSN？输入 no 更换', 'yes') == 'yes':
        return validate_dsn(previous, env, ctx, ns, services, allow_root=True)
    elif (choose('PG 配置方式',[('service','使用已发现的 PG Service'),('dsn','手工填写完整只读 DSN')]) if services is not None else ask('PG 配置方式：service（发现 Service）或 dsn（输入完整连接串）', 'service')) == 'service':
        if services is not None:
            candidates = [(name, f'{name} · TCP {", ".join(map(str,ports))}') for name,obj in sorted(services.items()) if (ports:=service_ports(obj)) and ('postgres' in name or 5432 in ports or service_match(discovered.hostname if discovered else None,name,ns))]
            options=candidates+[('manual','手工指定同命名空间中的 Service')]
            index=next((i for i,(name,_) in enumerate(candidates) if service_match(discovered.hostname if discovered else None,name,ns) or name=='postgres'),0)
            service=choose('选定 PG Service',options,index)
            if service is None: fail('未选择 PG Service')
            if service=='manual': service=label(ask('PG Service 名称','postgres'))
        else:
            service = label(ask('PG Service 名称', 'postgres'))
        obj = (services or {}).get(service) or get(ctx, ns, 'service', service)
        ports = service_ports(obj)
        if not ports:
            fail('所选 Service 没有 TCP 端口')
        default_port=discovered.port if discovered and service_match(discovered.hostname,service,ns) and discovered.port in ports else 5432 if 5432 in ports else ports[0]
        if services is not None and len(ports)==1:
            port=ports[0];print(f'PG Service：{service}.{ns}.svc:{port}（集群内地址）')
        else:
            port=int(ask('PG Service 端口',str(default_port)))
        if port not in ports:
            fail('端口不在该 Service 内')
        host = ask('用于连接和证书校验的主机名', f'{service}.{ns}.svc')
        if not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9.-]*', host):
            fail('PG 主机名格式错误；其他格式用完整 DSN')
        same_service = discovered and service_match(discovered.hostname,service,ns)
        db = ask('数据库名', unquote(discovered.path.lstrip('/')) if same_service and discovered.path.lstrip('/') else 'new-api')
        internal=internal_pg_service(host.lower(),port,ctx,ns,{service:obj})
        if getattr(a,'wizard',False) and internal:
            method=choose('PG 凭据方式',[('readonly','使用专用只读账号'),('root','共用已有 PG root：日常只读事务，维护无需再输入密码')])
            if method is None: fail('未选择 PG 凭据方式')
            shared_root=method=='root'
        if shared_root:
            if ask(f'确认将 {host}:{port}/{db} 的超级用户凭据保存到分析站 Secret？输入 ROOT')!='ROOT':
                fail('未确认共用 root，原设置保留')
            user='root'
            same_target=(discovered and discovered.hostname in (service,f'{service}.{ns}',f'{service}.{ns}.svc',f'{service}.{ns}.svc.cluster.local')
                         and (discovered.port or 5432)==port and unquote(discovered.path.lstrip('/'))==db
                         and unquote(discovered.username or '')=='root')
            saved=unquote(discovered.password or '') if same_target else ''
            password=ask('PG root 密码',saved,secret=True)
        else:
            user=ask('PG 专用只读用户名','analytics_readonly')
            password=ask('PG 只读密码',secret=True)
        sslmode = 'disable' if internal else 'verify-full'
        dsn = f'postgresql://{quote(user,safe="")}:{quote(password,safe="")}@{host}:{port}/{quote(db,safe="")}?sslmode={quote(sslmode,safe="")}'
    else:
        dsn = ask('PG 完整只读连接串（不会回显）', secret=True)
    dsn = validate_dsn(dsn, env, ctx, ns, services, allow_root=shared_root)
    if parse_qs(urlsplit(dsn).query).get('sslmode')==['disable']:
        print('PG TLS 已关闭：数据库连接不加密。请确认这段链路仅走受控内网。')
    if not shared_root and ask('确认这是 DBA 授权的只读账号，且已核对连接链路？输入 READONLY') != 'READONLY':
        fail('未确认只读账号，未保存')
    return dsn


def redis_inventory(ctx,ns,service,url,*,container=None,explain=False):
    """Use only a verified Service/Deployment pair and read-only redis-cli probes."""
    def reject(reason):
        if explain: fail(reason)
        return None
    obj=get(ctx,ns,'deployment',service,missing=True)
    svc=get(ctx,ns,'service',service,missing=True)
    selector=(svc or {}).get('spec',{}).get('selector',{})
    labels=(obj or {}).get('spec',{}).get('template',{}).get('metadata',{}).get('labels',{})
    if not selector or any(labels.get(k)!=v for k,v in selector.items()):
        return reject('Service 与同名 Redis Deployment 的 Selector 不匹配')
    slices=get(ctx,ns,'endpointslices','-l','kubernetes.io/service-name='+service)['items']
    endpoints=[ep for item in slices for ep in item.get('endpoints',[]) if ep.get('conditions',{}).get('ready') is True]
    pods={ep.get('targetRef',{}).get('name') for ep in endpoints if ep.get('targetRef',{}).get('kind')=='Pod'}
    ports={p['port'] for item in slices if any(ep.get('conditions',{}).get('ready') is True for ep in item.get('endpoints',[])) for p in item.get('ports',[]) if p.get('protocol','TCP')=='TCP' and p.get('port',0)>0}
    if len(endpoints)!=1 or len(pods)!=1 or len(ports)!=1 or url.scheme!='redis':
        return reject('Redis 不是单个 Ready Pod / TCP 目标端口，或当前连接不是普通 redis 协议')
    pod=next(iter(pods))
    if not pod or not re.fullmatch(r'[a-z0-9][a-z0-9.-]{0,252}',pod):
        return reject('Redis Endpoint 未绑定有效 Pod')
    user,password=unquote(url.username or ''),unquote(url.password or '')
    if not password or any(ord(ch)<32 for ch in user+password):
        return reject('未获得可用于探测的 Redis 认证信息')
    # Separate CONFIG GET calls work on Redis versions before 7 as well.
    program='''IFS= read -r REDISCLI_AUTH; IFS= read -r login; export REDISCLI_AUTH
set -- -h 127.0.0.1 -p "$1"
if [ -n "$login" ]; then set -- "$@" --user "$login"; fi
redis-cli --raw "$@" CONFIG GET port
redis-cli --raw "$@" CONFIG GET databases
redis-cli --raw "$@" INFO keyspace'''
    if explain:
        program+='\nredis-cli --raw "$@" INFO replication\nredis-cli --raw "$@" INFO cluster'
    command=['exec','-i','pod/'+pod]
    if container: command+=['-c',container]
    try:
        raw=run(ctx,ns,*command,'--','sh','-ec',program,'redis-probe',str(next(iter(ports))),description='只读检查 Redis DB',stdin=password+'\n'+user+'\n')
    except ConfigError:
        return reject('Redis Pod 内只读探测失败，请检查 exec 权限、sh/redis-cli 与运行状态')
    lines=raw.splitlines()
    try:
        port=int(lines[lines.index('port')+1]); databases=int(lines[lines.index('databases')+1])
    except (IndexError,ValueError):
        return reject('无法读取 Redis CONFIG GET port/databases，请检查密码、ACL 或 Redis 版本')
    if not 0<=port<=65535 or not 1<=databases<=65536 or '# Keyspace' not in lines:
        return reject('Redis TCP、逻辑数据库数量或 INFO keyspace 校验失败')
    if explain and (port!=next(iter(ports)) or 'role:master' not in lines or 'cluster_enabled:0' not in lines):
        return reject('本地 Redis 须为目标 TCP 端口上的非集群主实例；无法验证或不是可写主实例')
    used={int(m[1]) for m in re.finditer(r'^db([0-9]+):keys=[0-9]+,',raw,re.M)}
    return port,databases,used


def shared_redis_settings(a, services, discovered):
    """Return a URL for a separately selected DB, never the source's own DB."""
    if not discovered:
        return None
    try:
        url=urlsplit(discovered)
        source_db=int(url.path.strip('/') or '0')
        port=url.port or 6379
    except ValueError:
        return None
    service=next((name for name,svc in services.items() if service_match(url.hostname,name,a.namespace) and port in service_ports(svc)),None)
    if not service or url.scheme not in ('redis','rediss') or not url.password or url.query or url.fragment or source_db<0:
        return None
    print(f'已发现同 namespace Redis：{service}:{port}，New API 正在使用 DB {source_db}。')
    try:
        inventory=redis_inventory(a.context,a.namespace,service,url)
    except (ConfigError,KeyError,TypeError,ValueError):
        inventory=None
    if inventory is None:
        print('无法确认 Redis 的 TCP 端口或空闲 DB，不会自动复用。可手工填写已核对的认证 URL 或安装独立 Redis。')
        return None
    tcp,capacity,used=inventory
    if tcp==0:
        print('已有 Redis 的 TCP 端口为 0，当前不可复用；脚本不会改动共享 Redis，请先由管理员恢复 TCP 或选择独立服务。')
        return None
    free=[i for i in range(1,min(16,capacity)) if i!=source_db and i not in used]
    if not free:
        print('未发现可选择的空闲 Redis DB，请改用独立 Redis。')
        return None
    db=choose('选择空闲 Redis DB（不是端口，也不是安全隔离）',[(str(i),f'DB {i} · 当前无键') for i in free]+[('manual','不使用这个 Redis')])
    if db in (None,'manual'): return None
    if choose(f'确认 DB {db} 未预留给其他应用，复用当前 Redis？',[('yes','确认复用'),('no','不复用')],1)!='yes': return None
    return urlunsplit((url.scheme,url.netloc,'/'+db,'',''))


def redis_source_matches_service(discovered, services, namespace):
    """Recognize a source Service by its DNS names or literal ClusterIP."""
    if not discovered:
        return False
    try:
        host=(urlsplit(discovered).hostname or '').lower().rstrip('.')
    except ValueError:
        return False
    return bool(host) and any(
        service_match(host,name,namespace) or
        host in (obj.get('spec',{}).get('clusterIP'), *(obj.get('spec',{}).get('clusterIPs') or []))
        for name,obj in services.items()
    )


def local_redis_candidates(services, namespace, discovered, own_service):
    """Independent local discovery; never reinterpret New API's known local DB."""
    if redis_source_matches_service(discovered,services,namespace):
        return []
    candidates=[]
    for name,obj in services.items():
        if name==own_service: continue
        spec=obj.get('spec',{})
        ports=service_ports(obj)
        if spec.get('type')=='ExternalName' or not spec.get('selector'):
            continue
        if 'redis' not in name.lower() and 6379 not in ports:
            continue
        if len(ports)==1:
            candidates.append((name,ports[0]))
    return sorted(candidates,key=lambda item:(item[0]!='redis',item[0]))


def redis_workload_container(a, service):
    """Select only a Redis container explicitly belonging to the selected Service."""
    svc=get(a.context,a.namespace,'service',service,missing=True)
    app=get(a.context,a.namespace,'deployment',service,missing=True)
    template=(app or {}).get('spec',{}).get('template',{})
    selector=(svc or {}).get('spec',{}).get('selector',{})
    labels=template.get('metadata',{}).get('labels',{})
    if not selector or any(labels.get(k)!=v for k,v in selector.items()):
        fail('Service 与同名 Deployment 的 Selector 不匹配；可改为手工连接')
    containers=template.get('spec',{}).get('containers',[])
    matches=[c for c in containers if c.get('name')=='redis']
    if len(matches)==1: return matches[0]
    if len(containers)==1 and containers[0].get('name'): return containers[0]
    fail('无法唯一确定 Redis 容器，请手工配置连接')


def local_redis_credentials(a, container):
    """Read only explicitly named Redis environment sources or literal requirepass."""
    wanted=('REDIS_PASSWORD','REDISCLI_AUTH','REDIS_PASS','REDIS_USERNAME','REDIS_USER')
    refs={}
    for source in container.get('envFrom',[]):
        if source.get('prefix'): continue
        for kind in ('configMapRef','secretRef'):
            ref=source.get(kind,{})
            if ref.get('name'):
                refs.setdefault('sources',[]).append(('secret' if kind=='secretRef' else 'configmap',ref['name']))
    for entry in container.get('env',[]):
        if entry.get('name') in wanted:
            refs.setdefault('explicit',{})[entry['name']]=entry
    values=discovered_connections(a.context,a.namespace,refs,wanted)
    passwords={values[k] for k in wanted[:3] if values.get(k)}
    users={values[k] for k in wanted[3:] if values.get(k)}
    args=container.get('command',[])+container.get('args',[])
    # Do not evaluate shell commands or expand variables. Only recognize
    # an explicit literal redis-server argument.
    if args and any(str(v).rsplit('/',1)[-1]=='redis-server' for v in args[:1]):
        for i,arg in enumerate(args):
            value=(args[i+1] if arg=='--requirepass' and i+1<len(args) else
                   arg.split('=',1)[1] if arg.startswith('--requirepass=') else '')
            if value and not value.startswith('--') and '$' not in value and not any(ord(c)<32 for c in value):
                passwords.add(value)
    if len(passwords)!=1 or len(users)>1:
        return None
    return next(iter(users),''),next(iter(passwords))


def local_redis_settings(a, candidates, discovered):
    """Choose and validate an existing local cache, without altering Redis."""
    options=[(name,f'{name}:{port} · 本地 Service') for name,port in candidates]
    service=choose('选择本命名空间 Redis',options+[('back','返回缓存方式')])
    if service not in dict(candidates): return None,'未选择本地 Redis'
    port=dict(candidates)[service]
    try:
        container=redis_workload_container(a,service)
        method=choose('本地 Redis 认证方式',[
            ('discover','读取所选 Redis 工作负载明确引用的凭据（不回显）'),
            ('manual','手工输入 Redis 认证信息（不回显）'),
            ('back','返回缓存方式')
        ])
        if method not in ('discover','manual'): return None,'未确认 Redis 凭据'
        credential=None
        if method=='discover':
            try:
                credential=local_redis_credentials(a,container)
            except (ConfigError,ValueError,TypeError,KeyError,UnicodeError):
                credential=None
        if credential is None:
            if method=='discover':
                print('未能从所选 Redis 工作负载唯一取得密码，请手工输入；不会使用 New API 的其他 Redis 密码。')
            user=ask('Redis ACL 用户名（默认用户留空）')
            password=ask('本地 Redis 密码',secret=True)
            if not password:
                return None,'本地 Redis 缺少认证密码；不修改其配置，可手工选择其他服务'
            credential=(user,password)
        user,password=credential
        url=urlsplit(f'redis://{quote(user,safe="")}:{quote(password,safe="")}@{service}.{a.namespace}.svc:{port}/0')
        inventory=redis_inventory(a.context,a.namespace,service,url,container=container['name'],explain=True)
        if inventory is None:
            return None,'无法确认本地 Redis 的空闲 DB'
        tcp,capacity,used=inventory
        if not tcp:
            return None,'本地 Redis TCP 端口不可用'
        # Exclude DB 0, all visible used DBs and conservatively the source
        # DB number, even if its hostname does not match this Service.
        excluded={0}
        if discovered:
            try: excluded.add(int(urlsplit(discovered).path.strip('/') or '0'))
            except ValueError: pass
        free=[i for i in range(1,min(16,capacity)) if i not in used and i not in excluded]
        if not free:
            return None,'本地 Redis 未发现可选择的空闲非零 DB'
        db=choose('选择本地 Redis 空闲 DB（当前无键，不代表未预留）',
                  [(str(i),f'DB {i} · 当前无键') for i in free]+[('back','返回缓存方式')])
        if db not in {str(i) for i in free}: return None,'未选择本地 Redis DB'
        if choose(f'确认 {service} 的 DB {db} 未被 New API 或其他应用使用/预留？',
                  [('yes','确认复用'),('no','返回缓存方式')],1)!='yes':
            return None,'未确认本地 Redis DB 的独立用途'
        return urlunsplit((url.scheme,url.netloc,'/'+db,'','')),''
    except ConfigError as e:
        # ConfigError messages from these helpers are deliberately sanitized.
        return None,str(e)
    except (ValueError,TypeError,KeyError,UnicodeError):
        return None,'无法解析所选 Redis 的工作负载或只读探测结果'


def normalize_oss_endpoint(value):
    """Return the HTTPS S3 endpoint and, for Aliyun OSS, its signing region."""
    text=value.strip() if '://' in value else 'https://'+value.strip()
    try:
        u=urlsplit(text)
        host=(u.hostname or '').lower()
        port=u.port
    except ValueError:
        fail('OSS endpoint 格式无效')
    if u.scheme!='https' or not re.fullmatch(r'[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?',host) or u.username is not None or u.password is not None or u.path not in ('','/') or u.query or u.fragment or '?' in text or '#' in text or port==0:
        fail('OSS endpoint 请输入 HTTPS 域名，不带 Bucket、凭据、路径或参数')
    if host.endswith('.aliyuncs.com') and 'oss-' in host:
        match=re.fullmatch(r'(?:s3\.)?oss-([a-z]{2}-[a-z0-9]+(?:-[a-z0-9]+)*?)(-internal)?\.aliyuncs\.com',host)
        if not match or port is not None:
            fail('阿里云 OSS endpoint 不应带 Bucket 或自定义端口；例如 oss-cn-beijing-internal.aliyuncs.com')
        region,suffix=match.groups()
        return f'https://s3.oss-{region}{suffix or ""}.aliyuncs.com',region
    return 'https://'+u.netloc,''



def new_api_service_origin(context, namespace):
    service=get(context,namespace,'service','new-api',missing=True)
    deployment=get(context,namespace,'deployment','new-api',missing=True)
    selector=(service or {}).get('spec',{}).get('selector',{})
    workload=(deployment or {}).get('spec',{}).get('template',{}).get('metadata',{}).get('labels',{})
    if not selector or not workload or any(workload.get(k)!=v for k,v in selector.items()):
        return ''
    candidates=[p for p in service['spec'].get('ports',[]) if p.get('protocol','TCP')=='TCP' and 1<=p.get('port',0)<=65535]
    secure=next((p for p in candidates if p.get('name')=='https' or p.get('appProtocol')=='https'),None)
    port=secure or next((p for p in candidates if p['port']==3000),None)
    if not port:
        return ''
    return f'{"https" if secure else "http"}://new-api.{namespace}.svc:{port["port"]}'


def validate_customer_api(origin, source_from, environment, verified_service_origin=''):
    try:
        u=urlsplit(origin)
        port=u.port
        start=date.fromisoformat(source_from)
    except ValueError:
        fail('鉴权 Origin 或源日志保留起点格式错误')
    if u.scheme not in ('http','https') or not u.hostname or u.username is not None or u.password is not None or u.path not in ('','/') or '?' in origin or '#' in origin or port==0:
        fail('鉴权 Origin 只能包含协议、主机和端口')
    if environment=='production' and u.scheme!='https' and origin.rstrip('/')!=verified_service_origin:
        fail('正式环境仅允许 HTTPS 或已核对指向同 namespace New API 的内部 Service')
    if start.isoformat()!=source_from or not date(2000,1,1)<=start<=date.today():
        fail('覆盖起点必须是 2000-01-01 至今天的 YYYY-MM-DD，且已从源库核实')
    return origin.rstrip('/'),source_from

def config_value(text, key, value):
    pattern = re.compile(r'^(  '+re.escape(key)+r': ).*$' , re.M)
    updated, n = pattern.subn(lambda m: m[1]+json.dumps(value, ensure_ascii=False), text)
    if n != 1:
        fail(f'配置模板缺少或重复变量 {key}')
    return updated


def embed_lock_set(raw):
    if not isinstance(raw, str):
        fail('部署锁定配置格式无效')
    return {item.strip() for item in raw.split(',') if item.strip()}


def embed_lock_policy(text, allow):
    data = parse_installer_configmap(text)
    if CONFIG_LOCK_KEY not in data:
        fail('配置模板缺少部署锁定项')
    raw = data[CONFIG_LOCK_KEY]
    retained = [item for item in raw.split(',') if item.strip() not in EMBED_LOCKS and item.strip()]
    if not allow:
        retained.extend(EMBED_LOCKS)
    return config_value(text, CONFIG_LOCK_KEY, ','.join(retained))


def embed_configmap_status(live, ns, name, owner):
    if not live:
        fail('未找到分析站 ConfigMap')
    meta = live.get('metadata', {})
    if (meta.get('name') != name+'-config' or meta.get('namespace') != ns or
            meta.get('annotations', {}).get(OWNER) != owner or
            not meta.get('uid') or not meta.get('resourceVersion')):
        fail('分析站 ConfigMap 归属或身份不匹配')
    data = live.get('data', {})
    locked = embed_lock_set(data.get(CONFIG_LOCK_KEY, '')) & set(EMBED_LOCKS)
    print('嵌入会话在线管理：'+('部署锁定' if locked else '已授权（不代表已开启嵌入）'))
    print('  部署 Origin：'+('已配置（值不显示）' if data.get(EMBED_LOCKS[1]) else '未配置'))
    print('  实际启用、主密钥加密及被锁遮蔽的历史配置，以 Portal 鉴权与集成页面为准。')
    return locked


def embed_unlock_patch(live, ns, name, owner, container):
    locked = embed_configmap_status(live, ns, name, owner)
    if not locked:
        return []
    if live.get('immutable'):
        fail('ConfigMap 为不可变对象，不能解除锁定')
    data, meta = live['data'], live['metadata']
    # Do not change an ineffective ConfigMap or bypass another source of
    # deployment locks/HTTP settings. Only the managed single envFrom source.
    sources = container.get('envFrom', [])
    if len(sources) != 1 or sources[0].get('prefix') or sources[0].get('configMapRef', {}).get('name') != name+'-config':
        fail('容器使用其他环境变量来源，请人工核对部署锁定')
    env = {v.get('name'): v for v in container.get('env', [])}
    if CONFIG_LOCK_KEY in env or 'ANALYTICS_INSECURE_HTTP' in env or EMBED_LOCKS[1] in env:
        fail('存在显式环境变量覆盖，请人工核对部署锁定和 HTTPS 设置')
    if data.get('ANALYTICS_INSECURE_HTTP', '0') != '0':
        fail('必须先恢复 HTTPS / Secure Cookie 模式')
    # Verify the declared key reference, not the contents of any Secret.
    master = env.get('ANALYTICS_CONFIG_MASTER_KEY', {}).get('valueFrom', {}).get('secretKeyRef', {})
    if not master.get('name') or master.get('key') != 'ANALYTICS_CONFIG_MASTER_KEY':
        fail('未发现配置加密主密钥引用，请先由管理员核对（不读取 Secret）')
    raw = data[CONFIG_LOCK_KEY]
    next_value = ','.join(item for item in raw.split(',') if item.strip() not in EMBED_LOCKS)
    return [
        {'op':'test','path':'/metadata/uid','value':meta['uid']},
        {'op':'test','path':'/metadata/resourceVersion','value':meta['resourceVersion']},
        {'op':'test','path':'/data/'+CONFIG_LOCK_KEY,'value':raw},
        {'op':'replace','path':'/data/'+CONFIG_LOCK_KEY,'value':next_value},
    ]


def allow_embed_management(context, ns, name, owner, live, container):
    patch = embed_unlock_patch(live, ns, name, owner, container)
    if not patch:
        print('已允许后台管理嵌入会话，无需重复修改。')
        return
    print('仅移除两项嵌入锁定，不修改密钥、Origin、其他锁、RBAC 或 Pod。')
    print('先确认已升级支持嵌入配置中心的镜像，Portal 显示 AES-256-GCM / Secure，且没有被锁遮蔽的历史配置警告。')
    print('解除部署锁后，已存在的 Portal 覆盖值可能生效；不能确认时请返回，不要解锁。')
    if ask('确认已核对上述条件，输入 EMBED-MANAGE') != 'EMBED-MANAGE':
        fail('确认不匹配，未写入集群')
    args = ('patch','configmap',name+'-config','--type=json','--patch',json.dumps(patch),'--request-timeout=30s')
    run(context,ns,*args,'--dry-run=server',description='检查嵌入配置解锁')
    run(context,ns,*args,description='提交嵌入配置解锁')
    updated = get(context,ns,'configmap',name+'-config')
    if (embed_configmap_status(updated,ns,name,owner) or
            updated['metadata']['uid'] != live['metadata']['uid'] or
            updated.get('data',{}).get(CONFIG_LOCK_KEY) != patch[-1]['value']):
        fail('解锁提交后状态未确认，请重新检查，未重启服务')
    print('解锁已确认。请在同步和维护任务结束后手动重启分析站，再在后台配置嵌入。')
    print('本地安装文件不会覆盖线上授权；如安装检查发现旧文件不一致，请使用菜单10或 Kuboard 镜像更新。')


def label_docs(text, owner):
    # Only top-level metadata; never changes pod/service selectors.
    return re.sub(r'^metadata:\n', f'metadata:\n  annotations:\n    {OWNER}: "{owner}"\n', text, flags=re.M)


def config_access_resources(ns, name, owner):
    access=name+'-config-access'
    if len(access)>63:
        fail('应用名称过长，无法生成专用配置访问身份')
    meta=lambda: {'name':access,'namespace':ns,'annotations':{OWNER:owner}}
    return [
        {'apiVersion':'v1','kind':'ServiceAccount','metadata':meta(),'automountServiceAccountToken':False},
        {'apiVersion':'rbac.authorization.k8s.io/v1','kind':'Role','metadata':meta(),'rules':[
            {'apiGroups':[''],'resources':['configmaps'],'resourceNames':[name+'-config'],'verbs':['get','patch']},
            {'apiGroups':[''],'resources':['pods'],'resourceNames':[name+'-0'],'verbs':['get','delete']}]},
        {'apiVersion':'rbac.authorization.k8s.io/v1','kind':'RoleBinding','metadata':meta(),
         'subjects':[{'kind':'ServiceAccount','name':access,'namespace':ns}],
         'roleRef':{'apiGroup':'rbac.authorization.k8s.io','kind':'Role','name':access}}]


def config_access_spec(name):
    return {
        'serviceAccountName':name+'-config-access','automountServiceAccountToken':False,
        'containers':[{'name':'analytics','env':[
            {'name':'ANALYTICS_KUBE_CONFIGMAP','value':name+'-config'},
            *[{'name':'ANALYTICS_KUBE_'+key,'valueFrom':{'fieldRef':{'fieldPath':field}}} for key,field in
              [('NAMESPACE','metadata.namespace'),('POD','metadata.name'),('POD_UID','metadata.uid')]]],
            'volumeMounts':[{'name':'analytics-kube','mountPath':'/var/run/analytics-kube','readOnly':True}]}],
        'volumes':[{'name':'analytics-kube','projected':{'defaultMode':292,'sources':[
            {'serviceAccountToken':{'path':'token','expirationSeconds':3600}},
            {'configMap':{'name':'kube-root-ca.crt','items':[{'key':'ca.crt','path':'ca.crt'}]}}]}}]}


def contains_spec(actual, desired):
    """Compare a desired subset while tolerating API-defaulted fields."""
    if isinstance(desired,dict):
        return isinstance(actual,dict) and all(k in actual and contains_spec(actual[k],v) for k,v in desired.items())
    if isinstance(desired,list):
        return isinstance(actual,list) and all(any(contains_spec(item,want) for item in actual) for want in desired)
    return actual==desired


def config_access_status(context, ns, name, owner, sts):
    desired=config_access_spec(name)
    template=contains_spec(sts['spec']['template']['spec'],desired)
    expected=config_access_resources(ns,name,owner)
    rows=[]
    for kind,want in zip(('serviceaccount','role','rolebinding'),expected):
        live=get(context,ns,kind,name+'-config-access',missing=True)
        if live is None:
            rows.append((kind,'缺失'))
            continue
        if kind=='role':
            # Exact rule contents: an unexpected broader grant must not
            # be reported as healthy just because the required rules exist.
            ok=live.get('rules')==want['rules']
        elif kind=='rolebinding':
            subjects=[{k:v for k,v in x.items() if k!='apiGroup' or v} for x in live.get('subjects',[])]
            ok=subjects==want['subjects'] and live.get('roleRef')==want['roleRef']
        else:
            ok=live.get('automountServiceAccountToken') is False
        rows.append((kind,'正确' if ok else '不一致，请核对授权'))
    pod=get(context,ns,'pod',name+'-0',missing=True)
    pod_ready=bool(pod and contains_spec(pod.get('spec',{}),desired) and any(c.get('type')=='Ready' and c.get('status')=='True' for c in pod.get('status',{}).get('conditions',[])))
    print('在线配置授权检查：')
    for kind,result in rows:
        print(f'  {kind}: {result}')
    print('  StatefulSet 授权模板：'+('正确，无需修改' if template else '待补充，修改会滚动重建'))
    print('  当前 Pod：'+('已就绪且使用专用身份' if pod_ready else '尚未确认已就绪并使用新模板'))
    print('  这里只核对声明及 Pod 状态；实际 API 连通性以 Portal 检测为准。')
    return all(result=='正确' for _,result in rows),template,pod_ready


def app_templates(ns, name, node, host, image, pull, owner, settings_digest):
    values = {'namespace':ns,'name':name,'headless':name+'-headless','config':name+'-config','secret':name+'-secret','config-access':name+'-config-access','node':node,'host-path':host,'image':image,'listen':':3004','port':'3004'}
    docs = [json.dumps(item,ensure_ascii=False,indent=2)+'\n' for item in config_access_resources(ns,name,owner)]
    for fn in ('statefulset.yaml', 'service.yaml'):
        text = (TEMPLATES/fn).read_text()
        text = re.sub(r'(: )[^\n]+ # render:([a-z-]+)$', lambda m:m[1]+(values[m[2]] if m[2]=='port' else json.dumps(values[m[2]])), text, flags=re.M)
        if '# render:' in text:
            fail('应用模板还有未解析的参数')
        if fn == 'statefulset.yaml':
            # Version tags are checked by the target node on every Pod start.
            # Existing digest-pinned references keep the original pull policy.
            if '@' not in image:
                text = text.replace('        image: '+json.dumps(image)+'\n','        image: '+json.dumps(image)+'\n        imagePullPolicy: Always\n',1)
            text = text.replace('  template:\n    metadata:\n', f'  template:\n    metadata:\n      annotations:\n        analytics-site/settings-checksum: "{settings_digest}"\n', 1)
            if pull:
                text = text.replace('      # imagePullSecrets: [{name: analytics-registry}]', f'      imagePullSecrets: [{{name: {pull}}}]')
        docs.append(label_docs(text,owner))
    return '---\n'.join(docs)


def secret(ns, name, owner, data):
    return dict(apiVersion='v1',kind='Secret',metadata={'name':name,'namespace':ns,'annotations':{OWNER:owner}},type='Opaque',stringData=data)


SETUP_STEPS = (
    ('identity','环境 ID 和显示名称'), ('node','固定运行节点'),
    ('image','分析站镜像和拉取 Secret'), ('pg','PostgreSQL 来源与凭据'),
    ('redis','Redis 连接和独立 DB'), ('oss_config','OSS 开关、地址、Bucket 和地域'),
    ('oss_credentials','OSS 访问凭据'), ('admin','管理员密码和加密主密钥'),
    ('customer_api','对客 API 开关、鉴权地址和覆盖起点'), ('pg_maintenance','PG 在线维护开关'),
    ('embed_management','允许后台管理嵌入会话（可选）'),
    ('http_debug','管理入口：HTTPS / 内网 HTTP 调试（可选）'),
    ('sync_policy','同步启动、首次范围和 I/O 预算（可选）'), ('cache_policy','缓存与自动预热（可选）'), ('billing_display','账单显示单位和汇率（可选）'),
)

OPTIONAL_SETUP_STEPS={'http_debug','sync_policy','cache_policy','billing_display','embed_management'}


class SetupSession:
    def __init__(self, args, path):
        self.a=args
        self.path=path
        self.draft=path/'draft.json'
        self.previous=json.loads(private_read(path/'profile.json')) if (path/'profile.json').exists() else None
        if self.previous and (self.previous['context'],self.previous['namespace'])!=(args.context,args.namespace):
            fail('此配置目录已绑定其他上下文或 namespace；新环境请使用新目录')
        self.uid=namespace_uid(args.context,args.namespace)
        if self.previous and self.previous['namespace_uid']!=self.uid:
            fail('namespace 已不是该配置绑定的实例')
        self.values=read_values(path,self.previous) if self.previous else {}
        self.base_digest=(self.previous or {}).get('values_sha256','')
        self.completed={key for key,_ in SETUP_STEPS} if self.previous else set()
        if self.previous:
            # 已部署的旧配置默认保持原来的关闭状态，不因升级打开新入口。
            self.values.setdefault('customer_api',False)
            self.values.setdefault('pg_maintenance',False)
            # Old profiles never silently gain online authentication controls.
            self.values.setdefault('embed_management',False)
            # Existing installations keep the previous opt-in policy.
            self.values.setdefault('auto_warm',False)
            self.values.setdefault('history_cache_ttl',604800)
        self.hints=None
        if self.draft.exists() or self.draft.is_symlink():
            blob=json.loads(private_read(self.draft))
            if (blob['context'],blob['namespace'],blob['namespace_uid'],blob['base_digest'])!=(args.context,args.namespace,self.uid,self.base_digest):
                fail('草稿不属于当前目标或发布配置版本，请核对私密目录后再继续')
            self.values=blob['values']
            self.completed=set(blob['completed'])

    def save(self):
        data={'context':self.a.context,'namespace':self.a.namespace,'namespace_uid':self.uid,
              'base_digest':self.base_digest,'completed':sorted(self.completed),'values':self.values}
        private_write(self.draft,json.dumps(data,ensure_ascii=False,indent=2).encode())
        if self.a.wizard: remember_menu_target((self.a.context,self.a.namespace,self.path))

    def needs_identity(self):
        if 'identity' not in self.completed:
            fail('请先设置环境 ID 和显示名称')

    def discover(self):
        a,old,previous=self.a,self.values,self.previous
        if self.hints is not None:
            return self.hints
        services=None; connections={}
        if a.wizard:
            services,refs=discover(a.context,a.namespace)
            candidates=[f'{name}:{",".join(map(str,service_ports(obj))) or "无 TCP 端口"}' for name,obj in services.items() if 'postgres' in name or 'redis' in name or name=='new-api']
            print('已发现同命名空间服务：'+('、'.join(candidates) or '无匹配项'))
            refs_present=refs.get('sources') or refs.get('explicit')
            if refs_present and choose('是否读取 New API 已引用的 PG / Redis 连接参数？密码不会回显',[('yes','读取明确引用的配置'),('no','跳过凭据读取')])=='yes':
                connections=discovered_connections(a.context,a.namespace,refs)
        self.hints=(services,connections)
        return self.hints

    def edit_identity(self):
        a,old,previous=self.a,self.values,self.previous
        name=label(ask('分析站工作负载名称',old.get('name','analytics-site')))
        if len(name)>53 or previous and name!=old['name']:
            fail('名称不能超过 53 字符；现有配置不能改工作负载名称')
        env=(choose('分析站部署环境',[('mirror','测试镜像（只读连接实际 PG）'),('production','正式分析站（只读连接实际 PG）')],int(old.get('environment')=='production')) if a.wizard else ask('环境类型：mirror / production',old.get('environment','mirror')))
        if env not in ('mirror','production') or previous and env!=old['environment']:
            fail('环境类型无效或与原配置不一致')
        site=label(ask('环境 ID / 稳定来源站点（迁移用旧值）',old.get('site','')))
        display=ask('页面显示的环境名称',old.get('display','正式分析站' if env=='production' else site))
        if len(display)>80 or previous and site!=old['site']:
            fail('环境名称过长，或尝试更改绑定的环境 ID')
        old.update(name=name,environment=env,site=site,display=display)

    def edit_node(self):
        a,old,previous=self.a,self.values,self.previous
        nodes=get(a.context,a.namespace,'nodes')['items']
        candidates={n['metadata'].get('labels',{}).get('kubernetes.io/hostname'):n for n in nodes if not n['spec'].get('unschedulable')}
        defaults=[k for k in candidates if k]
        if not defaults: fail('没有可调度节点')
        node=(choose('选定数据所在节点',[(key,key) for key in defaults],defaults.index(old['node']) if old.get('node') in defaults else 0) if a.wizard else ask('固定节点的 kubernetes.io/hostname',old.get('node',defaults[0] if len(defaults)==1 else '')))
        if not node or sum(n['metadata'].get('labels',{}).get('kubernetes.io/hostname')==node for n in nodes)!=1 or node not in candidates:
            fail('节点不存在、不可调度或标签不唯一')
        host=HOST_PATH
        print(f'宿主数据目录固定为 {host}，容器内挂载 /data。')
        if previous and (host,node)!=(old['host'],old['node']):
            fail('请勿用设置脚本移动已有仓库的节点或目录')
        old.update(node=node,host=host)

    def edit_image(self):
        a,old,previous=self.a,self.values,self.previous
        saved_image=old.get('image','')
        saved_ref=saved_image.partition('@')[0]
        default_image=saved_ref if ':' in saved_ref.rsplit('/',1)[-1] else saved_image
        requested_image=ask('分析站镜像（建议填写 仓库/镜像:v版本号）',default_image)
        default_pull=old.get('pull','')
        if a.wizard and not previous and requested_image and '/' in requested_image:
            default_pull=pull_secret_suggestion(a.context,a.namespace,image_registry(requested_image))
            if default_pull:
                print(f'同仓库的 New API 已引用镜像拉取 Secret：{default_pull}（仅显示名称）。')
        pull=ask('镜像拉取 Secret（公共仓库留空，输入 - 不使用）',default_pull)
        if pull=='-': pull=''
        if pull: label(pull)
        if saved_image and requested_image==default_image:
            # 保留已有摘要或标签，不因同标签被重新发布而偷偷转换引用。
            image=analytics_image(saved_image)
        else:
            image=analytics_image(requested_image)
            if '@' not in image:
                mode=choose('镜像引用方式',[('tag','直接使用版本标签（推荐，无需 Docker / Buildx）'),('pin','查询仓库并锁定摘要（可选，需要 Buildx）')]) if a.wizard else 'tag'
                if mode is None:
                    fail('未确认镜像引用方式，未保存')
                if mode=='pin':
                    image=resolve_image(image,a.context,a.namespace,pull)
                    print(f'已读取镜像 {requested_image} 的仓库摘要。')
                    if choose(f'采用镜像版本 {image_version(image)}？',[('yes','确认采用'),('no','取消设置')])!='yes':
                        fail('未确认使用该镜像版本，未保存')
                else:
                    print('已使用明确版本标签；安装器未验证仓库清单，K3s 将在目标节点使用拉取 Secret 拉取镜像。')
        if '@' not in image:
            print('请确保版本标签不会被重新发布；如需完全固定镜像内容，可直接输入仓库@sha256摘要。')
        old.update(image=image,pull=pull)

    def edit_pg(self):
        a,old,previous=self.a,self.values,self.previous
        self.needs_identity()
        a=argparse.Namespace(**vars(a))
        services,connections=self.discover()
        if a.wizard and not a.pg_secret and not old.get('dsn') and choose('只读 PG 凭据来源',[('auto','使用已发现的地址，在下一步选择专用账号或共用 root'),('secret','从指定的只读 Secret 读取完整 DSN')])=='secret':
            a.pg_secret=label(ask('只读 PG Secret 名称'));a.pg_secret_key=ask('DSN 字段名','SQL_DSN')
        env=old['environment']
        pg_hint=None
        raw=connections.get('LOG_SQL_DSN') or connections.get('SQL_DSN')
        if raw:
            try:
                pg_hint=urlsplit(raw)
                if not pg_hint.hostname: pg_hint=None
            except ValueError:
                pass
        if pg_hint: print(f'New API 日志 PG：{pg_hint.hostname}/{unquote(pg_hint.path.lstrip("/"))}（密码隐藏）')
        dsn=pg_settings(a,a.context,a.namespace,env,old.get('dsn',''),services,pg_hint)
        if previous and pg_target(dsn)!=pg_target(old['dsn']):
            fail('修改 PG 连接目标须先完成仓库来源重绑定，不能直接重配')
        old["dsn"]=dsn

    def edit_redis(self):
        a,old,previous=self.a,self.values,self.previous
        self.needs_identity()
        services,connections=self.discover()
        name=old['name']
        shared_url=None
        source_redis=connections.get('REDIS_CONN_STRING') or connections.get('REDIS_URL')
        local_candidates=[]
        if a.wizard and not previous:
            shared_url=shared_redis_settings(a,services,source_redis)
            if not shared_url:
                local_candidates=local_redis_candidates(services,a.namespace,source_redis,name+'-redis')
            if not shared_url and 'redis' in services and not service_ports(services['redis']):
                print('发现 Redis，但 Service 无可用 TCP 端口；不会自动修改它。')
        if a.wizard:
            options=[('existing','沿用已确认的共享 Redis DB' if shared_url else '填写已核对的 Redis URL / DB'),('bundled','创建分析站专用 Redis（不修改已有 Redis）')]
            if local_candidates:
                options.insert(0,('local','使用已发现的本地 Redis（'+local_candidates[0][0]+':'+str(local_candidates[0][1])+'）'))
            default=old.get('redis_mode') or ('local' if local_candidates else 'existing' if shared_url or 'redis' in services else 'bundled')
            default_index=next((i for i,(key,_) in enumerate(options) if key==default),0)
            header=''
            if local_candidates:
                header='本地 Redis 独立发现：不复用或传递 New API 外部 Redis 的密码。'
            while True:
                redis_mode=choose('缓存方式',options,default_index,header=header) if local_candidates else choose('缓存方式',options,default_index)
                if redis_mode!='local': break
                shared_url,reason=local_redis_settings(a,local_candidates,source_redis)
                if shared_url:
                    redis_mode='existing'
                    break
                header=reason+'。可重新选择本地 Redis，或改用手工连接 / 独立安装。'
        else:
            redis_mode=ask('缓存方式：bundled（独立安装）或 existing（已有独立服务）',old.get('redis_mode','bundled'))
        if redis_mode not in ('bundled','existing') or previous and redis_mode!=old['redis_mode']:
            fail('缓存方式无效，或与现有安装不一致')
        if a.wizard and redis_mode=='bundled' and not old.get('redis_password'):
            if choose('生成分析站专用 Redis 密码？',[('yes','确认生成'),('no','返回设置')],1)!='yes':
                fail('未生成 Redis 密码，原草稿保留')
        redis_image=''; redis_password=old.get('redis_password') or (secrets.token_urlsafe(32) if redis_mode=='bundled' else '')
        if redis_mode=='bundled':
            redis_image=pinned_image(ask('独立 Redis 镜像（含摘要）',old.get('redis_image',REDIS_IMAGE)))
            redis_url=f'redis://:{redis_password}@{name}-redis.{a.namespace}.svc:6379/0'
        else:
            redis_url=shared_url or ask('Redis 认证 URL（不回显；共享时指定独立 DB）',old.get('redis_url',''),secret=True)
            rv=urlsplit(redis_url)
            if rv.scheme not in ('redis','rediss') or not rv.hostname or not rv.password:
                fail('需提供带认证的 Redis URL')
            if source_redis:
                original=urlsplit(source_redis)
                if any(service_match(rv.hostname,service,a.namespace) and service_match(original.hostname,service,a.namespace) for service in services):
                    db=int(rv.path.strip('/') or '0')
                    if db<=0 or db==int(original.path.strip('/') or '0'):
                        fail('复用 New API Redis 必须使用不同的非零 DB')
        old.update(redis_mode=redis_mode,redis_image=redis_image,redis_password=redis_password,redis_url=redis_url)

    def edit_oss_config(self):
        a,old,previous=self.a,self.values,self.previous
        self.needs_identity()
        site=old['site']
        backup=choose('对象备份',[('none','不用 OSS'),('oss','配置 OSS 对象存储')],int(old.get('backup')=='oss')) if a.wizard else ask('对象备份：none 或 oss',old.get('backup','none'))
        if backup not in ('none','oss'):
            fail('不支持该备份模式')
        endpoint=bucket=region=prefix=''
        if backup=='oss':
            endpoint,inferred_region=normalize_oss_endpoint(ask('OSS endpoint（可只输入域名，不带 Bucket）',old.get('endpoint','')))
            print('将使用 S3 兼容 endpoint：'+endpoint)
            bucket=label(ask('OSS bucket 名称',old.get('bucket','')))
            region=label(ask('OSS 签名地域',inferred_region or old.get('region','')))
            if inferred_region and region!=inferred_region:
                fail('签名地域须与 OSS endpoint 一致：'+inferred_region)
            prefix=ask('对象前缀（同一个 bucket 内按站点隔离）',old.get('prefix','analytics-site/'+site))
            if not re.fullmatch(r'[A-Za-z0-9_-]+(?:/[A-Za-z0-9_-]+)*',prefix):
                fail('对象前缀格式无效')
        if (backup,endpoint,bucket)!=(old.get('backup'),old.get('endpoint'),old.get('bucket')):
            self.completed.discard('oss_credentials')
            old.update(ak='',sk='',sts='')
        old.update(backup=backup,endpoint=endpoint,bucket=bucket,region=region,prefix=prefix)

    def edit_oss_credentials(self):
        a,old,previous=self.a,self.values,self.previous
        if 'oss_config' not in self.completed:
            fail('请先设置 OSS 开关、地址、Bucket 和地域')
        ak=sk=sts=''
        if old['backup']=='oss':
            ak=ask('OSS AK（不回显）',old.get('ak',''),secret=True)
            sk=ask('OSS SK（不回显）',old.get('sk',''),secret=True)
            sts=ask('OSS 临时 Session Token（长期 AK/SK 留空）',old.get('sts',''),secret=True)
            if not ak or not sk:
                fail('启用 OSS 须提供服务方签发的 AK 和 SK')
        old.update(ak=ak,sk=sk,sts=sts)

    def edit_admin(self):
        a,old,previous=self.a,self.values,self.previous
        if a.wizard and not old.get('admin'):
            if choose('生成管理员随机密码？迁移旧仓库仍可输入原主密钥',[('yes','确认生成'),('no','返回设置')],1)!='yes':
                fail('未生成账号凭据，原草稿保留')
        admin=old.get('admin') or secrets.token_urlsafe(32)
        master=old.get('master') or (ask('迁移原仓库用原主密钥；新部署留空生成',secret=True) or base64.b64encode(secrets.token_bytes(32)).decode())
        try:
            if len(base64.b64decode(master,validate=True))!=32: fail('配置主密钥须为 base64 编码的 32 字节')
        except ValueError:
            fail('配置主密钥须为 base64 编码的 32 字节')
        old.update(admin=admin,master=master)

    def edit_customer_api(self):
        self.needs_identity()
        a,old=self.a,self.values
        before=old.get('customer_api',not self.previous)
        selected=choose('对客 API',[('yes','开启：个人排行与 Request ID 日志'),('no','关闭：仅管理端')],0 if before else 1)
        if selected is None: fail('未修改对客 API')
        if selected=='no':
            old.update(customer_api=False)
            return
        service_origin=new_api_service_origin(a.context,a.namespace)
        origin=old.get('customer_api_origin') or service_origin
        if service_origin:
            print('已核对同 namespace 的 New API 鉴权 Service：'+service_origin)
        origin,start=validate_customer_api(ask('New API 鉴权 Origin（同源 Service 已预填；外部用 HTTPS）',origin),
                                           ask('已经核实的源日志保留起点 YYYY-MM-DD',old.get('customer_api_start','')),
                                           old['environment'],service_origin)
        if origin.startswith('http://') and origin==service_origin:
            if choose('New API Service 是集群内明文 HTTP；确认仅走受控集群网络？',[('no','返回，改用 HTTPS'),('yes','确认使用这个内部 Service')])!='yes':
                fail('未确认使用集群内 HTTP，原设置保留')
        if choose('确认已核对同源鉴权、个人排行口径、日志脱敏和覆盖区间？',[('no','暂不启用'),('yes','确认已完成验收')])!='yes':
            fail('尚未确认对客 API 验收，原设置保留；也可以选择关闭')
        old.update(customer_api=True,customer_api_origin=origin,customer_api_start=start)

    def edit_pg_maintenance(self):
        self.needs_identity()
        old=self.values
        enabled=old.get('pg_maintenance')
        current='未设置（默认选中开启）' if enabled is None else '已开启' if enabled else '已关闭'
        production=old['environment']=='production'
        environment='正式分析站' if production else '测试镜像'
        selected=choose(f'{environment} · PG 写维护 · 当前保存值：{current}',
                        [('no','保存为关闭（0）：仅保留只读诊断'),('yes','保存为开启（1）：开放维护入口，不自动执行')],int(enabled is not False))
        if selected is None: fail('未修改 PG 维护开关')
        if selected=='yes':
            access='正式环境从浏览器经受控 HTTPS 入口访问（可由 WAF 终止 TLS）' if production else '管理入口仅受控管理网可达'
            if choose(f'确认已核对目标 PG、{access}，且 root 由 DBA 授权？',
                      [('no','返回，保持原配置'),('yes','确认启用维护入口')])!='yes':
                fail('未确认 PG 维护授权，原设置保留')
        old['pg_maintenance']=selected=='yes'

    def edit_embed_management(self):
        self.needs_identity()
        if self.previous:
            print('已有站点的线上授权由主菜单第10项显式修改；这里仅保存本地部署模板策略。')
        options=[('yes','允许 Portal 加密管理（嵌入本身默认关闭）'),
                 ('no','由部署锁定，不允许在线修改')]
        before=self.values.get('embed_management',not self.previous)
        selected=choose('是否允许后台管理嵌入会话',options,0 if before else 1)
        if selected is None: fail('未修改嵌入管理授权')
        self.values['embed_management']=selected=='yes'

    def edit_http_debug(self):
        self.needs_identity()
        old=self.values
        options=[('https','HTTPS / WAF：HTTP 调试关闭，保留 Secure Cookie（默认）'),
                 ('http','内网直连 HTTP：HTTP 调试开启，关闭 Secure Cookie')]
        selected=choose('选择分析站管理入口模式',options,int(bool(old.get('http_debug'))))
        if selected is None: fail('未修改管理入口模式')
        if selected=='http':
            if choose('确认仅作临时内网调试、NodePort 只对受控管理网开放？HTTP 会明文传输密码和会话。',
                      [('no','返回，保持原配置'),('yes','确认开启内网 HTTP 调试')])!='yes':
                fail('未确认内网 HTTP 调试，原设置保留')
        old['http_debug']=selected=='http'

    def edit_sync_policy(self):
        old=self.values
        start=choose('分析站启动后的同步状态',[('paused','暂停，先验收快照和来源（推荐）'),('running','立即启用普通同步')],int(old.get('start_paused') is False))
        if start is None: fail('未修改同步策略')
        initial=int(ask('空仓库首次同步的天数（旧仓库不受影响）',str(old.get('initial_days',30))))
        pace=int(ask('应用 I/O 预算（字节/秒，不是物理磁盘限速）',str(old.get('io_bytes_per_second',4000000))))
        if not 1<=initial<=365 or not 1<=pace<=1000000000:
            fail('首次同步天数须在 1–365，I/O 预算须在 1–1000000000 B/s')
        old.update(start_paused=start=='paused',initial_days=initial,io_bytes_per_second=pace)

    def edit_cache_policy(self):
        old=self.values
        selected=choose('自动缓存预热（暂停同步期间也可执行）',[('yes','开启'),('no','关闭，仅手动预热')],int(not old.get('auto_warm',not self.previous)))
        if selected is None: fail('未修改预热策略')
        days=int(ask('自动预热完整自然日天数（0–365）',str(old.get('warm_days',60))))
        history=int(ask('历史结果缓存有效期（秒）',str(old.get('history_cache_ttl',2592000))))
        rolling=int(ask('滚动窗口缓存有效期（秒）',str(old.get('rolling_cache_ttl',600))))
        personal=int(ask('个人排行缓存有效期（秒）',str(old.get('self_cache_ttl',300))))
        if not 0<=days<=365 or not 60<=history<=2592000 or not 30<=rolling<=86400 or not 30<=personal<=86400:
            fail('预热天数或缓存 TTL 超出范围，请检查输入')
        old.update(auto_warm=selected=='yes',warm_days=days,history_cache_ttl=history,rolling_cache_ttl=rolling,self_cache_ttl=personal)

    def edit_billing_display(self):
        old=self.values
        unit=ask('每美元折合的原始 quota（仅显示和导出）',old.get('quota_per_unit','500000'))
        rate=ask('美元兑人民币汇率（仅显示和导出）',old.get('currency_rate','6.9'))
        try:
            qu,fx=Decimal(unit),Decimal(rate)
        except InvalidOperation:
            fail('额度单位和汇率必须是数字')
        if not qu.is_finite() or not fx.is_finite() or not 0<qu<=10**12 or not 0<fx<=1000:
            fail('额度单位或汇率超出允许范围')
        old.update(quota_per_unit=unit,currency_rate=rate)

    def generate(self):
        a,old,previous=self.a,self.values,self.previous
        missing=[title for key,title in SETUP_STEPS if key not in self.completed and key not in OPTIONAL_SETUP_STEPS and not (key=='oss_credentials' and old.get('backup')=='none')]
        if missing:
            fail('请先完成：'+'、'.join(missing))
        path=self.path
        vals=dict(old)
        vals.setdefault('embed_management',not previous)
        name,node,site,display,host,image,pull=(vals[k] for k in ('name','node','site','display','host','image','pull'))
        image=analytics_image(image)
        dsn,admin,master,redis_url,redis_mode,redis_image,redis_password=(vals[k] for k in ('dsn','admin','master','redis_url','redis_mode','redis_image','redis_password'))
        backup,endpoint,bucket,region,prefix=(vals[k] for k in ('backup','endpoint','bucket','region','prefix'))
        ak,sk,sts=(vals.get(k,'') for k in ('ak','sk','sts'))
        if backup=='oss' and (not ak or not sk): fail('需要有效的 OSS 凭据')
        owner=previous['owner'] if previous else secrets.token_hex(16)
        config=(TEMPLATES/'configmap.yaml').read_text().replace('name: analytics-site-config # render:config','name: '+name+'-config').replace('namespace: newapi-master # render:namespace','namespace: '+a.namespace)
        config=label_docs(config,owner)
        config=embed_lock_policy(config,vals['embed_management'])
        api_enabled=vals.get('customer_api',False)
        pg_enabled=vals.get('pg_maintenance',False)
        http_debug=vals.get('http_debug',False)
        config=config_value(config,'ANALYTICS_INSECURE_HTTP','1' if http_debug else '0')
        if api_enabled:
            saved_origin=vals.get('customer_api_origin','')
            service_origin=new_api_service_origin(a.context,a.namespace) if saved_origin.startswith('http://') else ''
            origin,source_from=validate_customer_api(saved_origin,vals.get('customer_api_start',''),vals['environment'],service_origin)
            for key,value in {'CUSTOMER_API_AUTH_ORIGIN':origin,'CUSTOMER_API_SOURCE_FROM':source_from,
                              'SELF_RANKING_ACK':'isolated-compatibility-test','LOG_COMPAT_ACK':'isolated-redacted-compatibility-test'}.items():
                config=config_value(config,'ANALYTICS_'+key,value)
        for key,value in {'LOCAL_SITE':site,'ENVIRONMENT_NAME':display,'CUSTOMER_API_ENABLED':'1' if api_enabled else '0','PG_MAINTENANCE_ENABLED':'1' if pg_enabled else '0'}.items():
            config=config_value(config,'ANALYTICS_'+key,value)
        config_overrides={'start_paused':'START_PAUSED','initial_days':'INITIAL_DAYS','io_bytes_per_second':'IO_BYTES_PER_SEC',
                          'quota_per_unit':'QUOTA_PER_UNIT','currency_rate':'CURRENCY_RATE',
                          'auto_warm':'AUTO_WARM_ENABLED','warm_days':'HISTORY_WARM_DAYS','history_cache_ttl':'HISTORY_CACHE_TTL_SECONDS',
                          'rolling_cache_ttl':'ROLLING_CACHE_TTL_SECONDS','self_cache_ttl':'SELF_CACHE_TTL_SECONDS'}
        for key,var in config_overrides.items():
            if key in vals:
                value=vals[key]
                config=config_value(config,'ANALYTICS_'+var,('1' if value else '0') if isinstance(value,bool) else str(value))
        if backup=='oss':
            for key,value in {'TARGET':'s3','S3_ENDPOINT':endpoint,'S3_BUCKET':bucket,'S3_PREFIX':prefix,'S3_REGION':region,'S3_PATH_STYLE':'false'}.items():
                config=config_value(config,'ANALYTICS_BACKUP_'+key,value)
        creds={"ANALYTICS_MIRROR_PG_DSN":dsn,"ANALYTICS_ADMIN_PASSWORD":admin,"ANALYTICS_CONFIG_MASTER_KEY":master,"ANALYTICS_REDIS_URL":redis_url,"ANALYTICS_REDIS_NAMESPACE":name+'-'+site}
        if backup=='oss':
            creds.update(ANALYTICS_BACKUP_S3_ACCESS_KEY=ak,ANALYTICS_BACKUP_S3_SECRET_KEY=sk,ANALYTICS_BACKUP_S3_SESSION_TOKEN=sts)
        settings=[config,json.dumps(secret(a.namespace,name+'-secret',owner,creds),indent=2)+'\n']
        redis=''
        if redis_mode=='bundled':
            settings.append(json.dumps(secret(a.namespace,name+'-redis',owner,{'REDIS_PASSWORD':redis_password}),indent=2)+'\n')
            redis=(TEMPLATES/'redis.yaml').read_text().replace('analytics-site-redis',name+'-redis').replace('{app: analytics-site}', '{app: '+name+'}').replace('namespace: newapi-master','namespace: '+a.namespace)
            redis=re.sub(r'(?m)^        image: .+$','        image: '+redis_image,redis)
            redis=label_docs(redis,owner)
        rendered_settings='---\n'.join(settings)
        app=app_templates(a.namespace,name,node,host,image,pull,owner,digest(rendered_settings.encode()))
        artifacts={k:v.encode() for k,v in zip(FILES,(rendered_settings,redis,app))}
        for k,v in artifacts.items(): private_write(path/k,v)
        values=json.dumps(vals,ensure_ascii=False,indent=2).encode()
        private_write(path/'values.json',values)
        private_write(path/'profile.json',json.dumps(dict(context=a.context,namespace=a.namespace,namespace_uid=self.uid,owner=owner,values_sha256=digest(values),checksums={k:digest(v) for k,v in artifacts.items()}),indent=2).encode())
        print(f'已生成 {path} 下的部署文件（0600，未应用）。')
        print('首次生成的管理员密码在 settings.yaml；不要提交或转发文件。')
        if self.draft.exists():
            private_read(self.draft)
            self.draft.unlink()
        if a.wizard: remember_menu_target((a.context,a.namespace,path))

    def edit(self, step):
        getattr(self,'edit_'+step)()
        self.completed.add(step)
        self.save()

    def wizard(self):
        feedback='每项保存后返回此页。退出会保留已完成的草稿，不会提交集群。'
        focus=0
        while True:
            options=[]
            for key,title in SETUP_STEPS:
                state='已保存' if key in self.completed else '使用默认值' if key in OPTIONAL_SETUP_STEPS else '未设置'
                if key=='oss_credentials' and self.values.get('backup')=='none': state='不适用（OSS 关闭）'
                if key=='cache_policy': state='自动预热开启' if self.values.get('auto_warm',not self.previous) else '自动预热关闭'
                if key=='http_debug': state='内网 HTTP 调试' if self.values.get('http_debug') else 'HTTPS / Secure Cookie'
                if key=='embed_management': state='允许后台管理（不自动启用）' if self.values.get('embed_management',not self.previous) else '部署锁定'
                options.append((key,f'[{state}] {title}'))
            options.extend([('generate','生成部署 YAML（不应用到集群）'),('back','返回主菜单，保留草稿')])
            key=choose('分步设置',options,focus,header=feedback+'\n')
            if key in (None,'back'): return
            focus=next(i for i,(k,_) in enumerate(options) if k==key)
            try:
                if key=='generate':
                    self.generate()
                    return
                self.edit(key)
                feedback='本项已保存。可继续选择其他项目，或返回主菜单。'
                focus=min(focus+1,len(SETUP_STEPS))
                if key=='oss_credentials' and self.values['backup']=='oss':
                    try:
                        feedback='OSS 凭据已保存。'+offer_oss_restore(self.path,self.values)
                    except ConfigError as error:
                        feedback=f'OSS 凭据已保存；备份检查未完成：{error}'
            except ConfigError as error:
                feedback=f'未完成：{error}。此前已保存的项目不变。'
            except (TypeError,KeyError,ValueError,OSError):
                feedback='本项输入或集群响应无效。此前已保存的项目不变。'


def setup(a,path):
    session=SetupSession(a,path)
    if a.wizard:
        session.wizard()
        return
    resume=session.draft.exists() and not session.previous
    # 保持已有命令行输入契约；对客 API 与写维护须在分步向导中确认。
    for step in ('customer_api','pg_maintenance'):
        session.values.setdefault(step,False)
        session.completed.add(step)
    for step,_ in SETUP_STEPS:
        if step in ('customer_api','pg_maintenance') or step in OPTIONAL_SETUP_STEPS: continue
        if step=='oss_credentials' and session.values.get('backup')=='none': continue
        if step not in session.completed or not resume:
            session.edit(step)
    session.generate()


def resources(v):
    name=v['name']
    app=[('statefulset',name),('service',name),('service',name+'-headless')]
    app.extend((kind,name+'-config-access') for kind in ('rolebinding','role','serviceaccount'))
    redis=[('deployment',name+'-redis'),('service',name+'-redis'),('networkpolicy',name+'-redis-ingress')] if v['redis_mode']=='bundled' else []
    settings=[('configmap',name+'-config'),('secret',name+'-secret')]
    if redis: settings.append(('secret',name+'-redis'))
    return app,redis,settings


def check_owner(context, ns, owner, items):
    for kind,name in items:
        # Do not fetch Kubernetes Secret data during status or ownership checks.
        output=run(context,ns,'get',kind,name,'--ignore-not-found','-o',f'go-template={{{{.metadata.name}}}}|{{{{index .metadata.annotations "{OWNER}"}}}}','--request-timeout=15s',description='核对安装归属')
        if output and output.strip()!=name+'|'+owner:
            fail(f'{kind}/{name} 已存在但不属于此配置，拒绝覆盖或删除')


def prepare_host(context, ns, v):
    nodes=get(context,ns,'nodes')['items']
    matching=[n for n in nodes if n['metadata'].get('labels',{}).get('kubernetes.io/hostname')==v['node']]
    if len(matching)!=1:
        fail('目标节点标签不唯一')
    expected={x['address'] for x in matching[0]['status']['addresses'] if x['type']=='InternalIP'}
    local={y['local'] for x in json.loads(subprocess.check_output(['ip','-j','addr','show'])) for y in x['addr_info']}
    if not expected&local:
        fail('未确认本机是目标节点；请在目标节点手工准备目录')
    dest=Path(v['host'])
    if dest.resolve()!=dest or not dest.parent.is_dir():
        fail('目录不能经过符号链接，父目录须预先存在')
    try:
        dest.mkdir(mode=0o700)
    except FileExistsError:
        pass
    else:
        os.chown(dest,65532,65532)
    st=dest.lstat()
    if not stat.S_ISDIR(st.st_mode) or (st.st_uid,st.st_gid,stat.S_IMODE(st.st_mode))!=(65532,65532,0o700):
        fail('数据目录须属 65532:65532 且权限 0700；脚本不会修改已有目录')


def menu_home():
    return Path.home()/'.analytics-k3s'


def target_from_files(path):
    if not path.is_absolute() or path.is_symlink() or not path.is_dir() or stat.S_IMODE(path.stat().st_mode)!=0o700:
        return None
    for filename in ('draft.json','profile.json'):
        file=path/filename
        if file.exists() or file.is_symlink():
            data=json.loads(private_read(file))
            context,ns=data['context'],label(data['namespace'])
            if isinstance(context,str) and context and not any(ord(c)<32 for c in context):
                return context,ns,path
    return None


def remember_menu_target(target):
    context,ns,path=target
    try:
        home=private_dir(menu_home())
        private_write(home/'last-target.json',json.dumps({'context':context,'namespace':ns,'path':str(path.resolve())}).encode())
    except (ConfigError,OSError):
        # 记忆仅用于界面恢复，不影响仓库配置和部署检查。
        pass


def restore_menu_target():
    home=menu_home()
    try:
        if home.is_symlink() or not home.is_dir() or stat.S_IMODE(home.stat().st_mode)!=0o700:
            return None
        recent=home/'last-target.json'
        if recent.exists():
            try:
                data=json.loads(private_read(recent))
                target=target_from_files(Path(data['path']))
                if target and target[:2]==(data['context'],data['namespace']): return target
            except (ConfigError,OSError,ValueError,KeyError,TypeError):
                pass
        # 兼容旧版：只有一个有效目标时恢复它，不猜多个配置中的任意一个。
        candidates=[]
        for path in home.iterdir():
            try:
                target=target_from_files(path)
                if target: candidates.append(target)
                if len(candidates)>1: return None
            except (ConfigError,OSError,ValueError,KeyError,TypeError):
                continue
        return candidates[0] if candidates else None
    except OSError:
        return None


def show_pg_root_password(target):
    if not use_terminal_ui() or not terminal_ui():
        fail('仅在增强终端菜单临时显示密码；请使用 ./install.sh 打开交互终端')
    context,ns,path=target
    record=path/'profile.json' if (path/'profile.json').exists() else path/'draft.json'
    metadata=json.loads(private_read(record))
    if (context,ns)!=(metadata['context'],metadata['namespace']):
        fail('配置不属于当前选择的目标，未读取 Secret')
    values=read_values(path,metadata) if record.name=='profile.json' else metadata['values']
    if not values.get('dsn'):
        fail('请先设置 PG 地址，以便核对 root 凭据属于同一实例')
    if choose(f'是否已核实 {context}/{ns} 实际是隔离测试镜像？（页面环境名称不能证明目标）',
              [('no','取消，不读取'),('yes','确认仅从实际镜像读取并临时显示')])!='yes':
        return False
    if namespace_uid(context,ns)!=metadata['namespace_uid']:
        fail('namespace 身份不匹配，未读取 Secret')
    services,refs=discover(context,ns)
    connections=discovered_connections(context,ns,refs,('SQL_DSN','LOG_SQL_DSN'))
    selected=urlsplit(values['dsn'])
    for key in ('LOG_SQL_DSN','SQL_DSN'):
        if key not in connections: continue
        source=urlsplit(connections[key])
        same_host=source.hostname==selected.hostname or any(service_match(source.hostname,svc,ns) and service_match(selected.hostname,svc,ns) for svc in services)
        if not same_host or (source.port or 5432,unquote(source.path))!=(selected.port or 5432,unquote(selected.path)):
            continue
        password=unquote(source.password or '')
        if unquote(source.username or '')=='root' and password and password.isprintable():
            # 仅在全屏备用缓冲区展示，禁止回退成普通 print 或写入文件。
            terminal_ui().select('镜像 PG root 密码（仅供当前查看）',[('close','关闭密码窗口')],
                                 header=f'来源：New API 的 {key}（未验证密码是否已轮换）\n密码：{password}\n请勿录屏、截图或复制到配置文件。按 Enter 或 Esc 隐藏。')
            return True
    fail('未找到与分析站目标相同、带密码的 PG root 连接配置')


def choose_menu_target():
    try:
        result = subprocess.run(['kubectl', 'config', 'get-contexts', '-o', 'name'],
                                text=True, capture_output=True, timeout=10, check=True)
    except (subprocess.SubprocessError, OSError):
        fail('无法列出本机 kubeconfig 上下文，请确认已安装 kubectl 并配置集群')
    contexts = [entry for entry in result.stdout.splitlines() if entry.strip()]
    if not contexts:
        fail('本机 kubeconfig 没有可用的上下文')
    selected=choose('选择已核对的集群',[(str(i),context) for i,context in enumerate(contexts,1)])
    if selected is None: return None
    context=contexts[int(selected)-1]
    namespaces=[]
    try:
        namespaces=sorted(v['metadata']['name'] for v in (get(context,'newapi-master','namespaces') or {}).get('items',[]))
    except (ConfigError,ValueError,KeyError):
        pass
    options=[(name,name) for name in namespaces]+[('manual','手工指定命名空间')]
    if namespaces:
        chosen=choose('选择命名空间',options,namespaces.index('newapi-master') if 'newapi-master' in namespaces else len(options)-1)
        if chosen is None: return None
        namespace=label(ask('命名空间','newapi-master')) if chosen=='manual' else label(chosen)
    else:
        namespace=label(ask('命名空间（无法列出，输入已核对的名称）','newapi-master'))
    # 可重复找到同一配置；不同 context 或 namespace 不共用目录。
    suffix = digest(f'{context}/{namespace}'.encode())[:12]
    default = menu_home()/f'{namespace}-{suffix}'
    path = Path(ask('仓库外的私密配置目录', str(default))).expanduser()
    if path == default:
        default.parent.mkdir(mode=0o700, exist_ok=True)
    return context, namespace, path


def show_menu_status(target):
    values = {}
    message = '未设置部署配置'
    if target:
        context, ns, path = target
        print(f'目标：{context} / {ns}    配置目录：{path}')
        try:
            if (path/'profile.json').exists():
                profile = json.loads(private_read(path/'profile.json'))
                if (context, ns) != (profile['context'], profile['namespace']):
                    fail('目录属于另一个目标，请重新选择')
                values = read_values(path, profile)
                intact = all(digest(private_read(path/name)) == profile['checksums'][name] for name in FILES)
                message = '本地配置已生成（未代表已部署）' if intact else '部署文件有变化，请重新设置'
            if (path/'draft.json').exists():
                draft=json.loads(private_read(path/'draft.json'))
                if (context,ns)!=(draft['context'],draft['namespace']): fail('草稿属于另一个目标')
                values=draft['values']
                done=sum(key in draft['completed'] or key=='oss_credentials' and values.get('backup')=='none' for key,_ in SETUP_STEPS)
                message=f'有未生成的草稿（{done}/{len(SETUP_STEPS)} 项就绪）；进入分步设置续填'
        except (ConfigError, OSError, ValueError, KeyError, TypeError):
            message = '现有配置无法核验；请检查私密文件或重新选择目录'
    else:
        print('目标：未选择    命名空间默认 newapi-master')
    print('状态：'+message)
    print('固定设置：NodePort 32004 · 数据目录 '+HOST_PATH)
    for title, key in (('环境 ID', 'site'), ('环境名称', 'display'), ('固定节点', 'node')):
        print(f'  {title}：{values.get(key) or "未设置"}')
    print(f'  分析站镜像版本（本地配置）：{image_version(values.get("image", ""))}')
    pg = '已设置（凭据隐藏）' if values.get('dsn') else '未设置'
    redis = '已设置（凭据隐藏）' if values.get('redis_url') else '未设置'
    oss = '已关闭' if values.get('backup')=='none' else '已设置（凭据隐藏）' if values.get('ak') and values.get('sk') else '未设置'
    admin = '已设置（凭据隐藏）' if values.get('admin') and values.get('master') else '未设置'
    print(f'  PG：{pg}    Redis：{redis}    OSS：{oss}    管理密码和主密钥：{admin}')
    mode={'mirror':'测试镜像','production':'正式分析站'}.get(values.get('environment'),'未设置')
    api='开启' if values.get('customer_api') else '关闭' if 'customer_api' in values else '未设置（新配置默认选择开启）'
    maintain='开启' if values.get('pg_maintenance') else '关闭' if 'pg_maintenance' in values else '未设置（新配置默认选中开启）'
    http='内网 HTTP 调试' if values.get('http_debug') else 'HTTPS / Secure Cookie'
    print(f'  部署环境：{mode}    对客 API：{api}    PG 写维护：{maintain}')
    print(f'  管理入口（本地配置）：{http}')
    print('  嵌入会话管理（本地配置）：'+('允许后台配置' if values.get('embed_management') else '部署锁定' if 'embed_management' in values else '未记录；新装默认允许，旧站点通过第10项核对'))
    print('  自动预热：'+('开启' if values.get('auto_warm',True) else '关闭')+f' · 历史 {values.get("warm_days",60)} 天 · 历史 TTL {values.get("history_cache_ttl",2592000)} 秒（Portal 可覆盖）')


def selected_local_values(target):
    context,ns,path=target
    record=path/'profile.json' if (path/'profile.json').exists() else path/'draft.json'
    if not record.is_file(): fail('请先填写并保存这套部署的相关设置')
    metadata=json.loads(private_read(record))
    if (metadata['context'],metadata['namespace'])!=(context,ns): fail('配置目录不属于当前选择的目标')
    return read_values(path,metadata) if record.name=='profile.json' else metadata['values']


def show_admin_password(target):
    ui=terminal_ui() if use_terminal_ui() else None
    if not ui: fail('仅在增强终端菜单临时显示密码；请通过 ./install.sh 进入交互终端')
    context,ns,path=target
    source='最近生成的部署配置' if (path/'profile.json').exists() else '尚未生成 YAML 的本地草稿'
    if choose(f'临时显示 {context}/{ns} 的分析站管理员登录密码？',
              [('no','取消'),('yes','确认显示，仅本机查看')],
              header=f'凭据来源：{source}\n配置目录：{path}\n不读取集群内正在生效的密码。')!='yes': return False
    password=selected_local_values(target).get('admin','')
    if not isinstance(password,str) or not password or not password.isprintable():
        fail('当前配置未保存有效的管理员登录密码')
    ui.select('分析站管理员登录密码（ANALYTICS_ADMIN_PASSWORD）',[('close','关闭密码窗口')],
              header=f'来源：{source}\n管理员登录密码：{password}\n请勿录屏、截图或转发。按 Enter 或 Esc 隐藏。')  # 仅全屏显示，不写 stdout。
    return True


class NoOSSRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None


def oss_list_request(values, prefix, marker='', now=None):
    endpoint,region_hint=normalize_oss_endpoint(values['endpoint'])
    region=values['region']
    if region_hint and region_hint!=region: fail('OSS endpoint 与签名地域不一致')
    host=label(values['bucket'])+'.'+urlsplit(endpoint).netloc.lower()
    params={'prefix':prefix,'max-keys':'100'}
    if marker: params['marker']=marker
    query='&'.join(quote(k,safe='')+'='+quote(v,safe='') for k,v in sorted(params.items()))
    now=now or datetime.now(timezone.utc)
    stamp=now.strftime('%Y%m%dT%H%M%SZ'); day=stamp[:8]
    empty=hashlib.sha256(b'').hexdigest()
    headers={'host':host,'x-amz-content-sha256':empty,'x-amz-date':stamp}
    if values.get('sts'): headers['x-amz-security-token']=values['sts']
    if any(any(ord(c)<32 or ord(c)==127 for c in value) for value in [values['ak'], *headers.values()]):
        fail('OSS 凭据或请求头格式无效')
    signed=';'.join(sorted(headers))
    canonical_headers=''.join(k+':'+headers[k]+'\n' for k in sorted(headers))
    canonical='\n'.join(('GET','/',query,canonical_headers,signed,empty))
    scope=f'{day}/{region}/s3/aws4_request'
    source='AWS4-HMAC-SHA256\n'+stamp+'\n'+scope+'\n'+hashlib.sha256(canonical.encode()).hexdigest()
    derived=('AWS4'+values['sk']).encode()
    for part in (day,region,'s3','aws4_request'):
        derived=hmac.digest(derived,part.encode(),'sha256')
    signature=hmac.digest(derived,source.encode(),'sha256').hex()
    headers['Authorization']=f'AWS4-HMAC-SHA256 Credential={values["ak"]}/{scope}, SignedHeaders={signed}, Signature={signature}'
    return urllib.request.Request('https://'+host+'/?'+query,headers=headers,method='GET')


def list_existing_oss_backups(values):
    prefix=values['prefix'].strip('/')+'/snapshots/'
    if not re.fullmatch(r'[A-Za-z0-9_-]+(?:/[A-Za-z0-9_-]+)*/snapshots/',prefix):
        fail('OSS 对象前缀无效')
    key_pattern=re.compile(re.escape(prefix)+r'(mirror-[0-9]{19})/analytics-site-\1-backup-[0-9]{19}\.(tar\.gz|objects\.json)')
    opener=urllib.request.build_opener(urllib.request.ProxyHandler({}),NoOSSRedirect())
    marker=''; backups=[]
    for _ in range(3):
        try:
            with opener.open(oss_list_request(values,prefix,marker),timeout=8) as response:
                raw=response.read(1024*1024+1)
        except urllib.error.HTTPError as ex:
            ex.close()
            fail(f'OSS 只读列表检查失败（HTTP {ex.code}）；请核对内网、地域及 ListBucket 权限')
        except (OSError, urllib.error.URLError):
            fail('OSS 内网地址无法访问；请检查网络和 TLS')
        if len(raw)>1024*1024: fail('OSS 列表响应超过大小限制')
        try:
            root=ET.fromstring(raw)
        except ET.ParseError:
            fail('OSS 返回的不是有效备份列表')
        if root.tag.rsplit('}',1)[-1]!='ListBucketResult': fail('OSS 返回的不是备份列表')
        entries=root.findall('{*}Contents')
        for item in entries:
            key=item.findtext('{*}Key',''); match=key_pattern.fullmatch(key)
            if match: backups.append((key,match[1],match[2]))
        if root.findtext('{*}IsTruncated','false').lower()!='true': return backups,False
        next_marker=root.findtext('{*}NextMarker') or (entries[-1].findtext('{*}Key','') if entries else '')
        if not next_marker.startswith(prefix) or next_marker<=marker or len(next_marker)>2048 or not next_marker.isprintable():
            fail('OSS 列表页标记异常，已停止检查')
        marker=next_marker
    return backups,True


def offer_oss_restore(path,values):
    if values.get('backup')!='oss' or not all(values.get(key) for key in ('endpoint','bucket','region','prefix','ak','sk')):
        fail('请先完成 OSS 地址和访问凭据设置')
    if choose('用已配置的凭据只读检查 OSS 备份列表？',[('no','取消，不访问 OSS'),('yes','确认，只列备份')])!='yes': return '已取消 OSS 检查。'
    backups,partial=list_existing_oss_backups(values)
    if not backups:
        return '本次检查范围内没有找到分析站备份。' if partial else '该 OSS 前缀没有找到分析站备份。'
    options=[('skip','暂不同步')]+[(key,f'{snapshot} · {format_name}') for key,snapshot,format_name in sorted(backups,reverse=True)]
    selection=choose(f'发现 {len(backups)} 份备份{ "（仅检查前三页）" if partial else ""}，是否记录待恢复的备份？',options,
                     header='此处仅保存选择。恢复前须校验备份的来源和完整性。')
    if selection in (None,'skip'): return '检测到备份，暂不同步。'
    # 此时仅持久化待恢复选择，不下载、不改启动目录；恢复使用已有的来源验证流程。
    private_write(path/'oss-restore-plan.json',json.dumps({'bucket':values['bucket'],'key':selection},ensure_ascii=False,indent=2).encode())
    return '已保存 OSS 恢复选择到 oss-restore-plan.json；尚未下载或执行恢复。'


def resource_quantity(value, kind):
    # Compare the exact quantities even when the API canonicalizes 1000m
    # to 1 or 1024Mi to 1Gi. Only positive CPU/memory quantities are accepted.
    if not isinstance(value,str) or len(value)>40:
        fail('CPU 或内存数量格式无效')
    match=re.fullmatch(r'([0-9]+(?:\.[0-9]+)?)([a-zA-Z]*)',value)
    factors={'':1,'m':Decimal('0.001'),'u':Decimal('0.000001'),'n':Decimal('0.000000001')} if kind=='cpu' else {'':1,'k':1000,'M':10**6,'G':10**9,'T':10**12,'Ki':1024,'Mi':1024**2,'Gi':1024**3,'Ti':1024**4}
    if not match or match[2] not in factors:
        fail('CPU 或内存数量格式无效（例如 2、500m、4Gi、512Mi）')
    result=Decimal(match[1])*factors[match[2]]
    if result<=0:
        fail('CPU 或内存必须大于零')
    return result


def cpu_memory_resources(resources):
    out={}
    for group in ('requests','limits'):
        raw=resources.get(group,{})
        if not isinstance(raw,dict): fail('容器资源配置格式无效')
        out[group]={k:raw[k] for k in ('cpu','memory') if k in raw}
        for k,v in out[group].items(): resource_quantity(v,k)
    return out


def same_cpu_memory(left,right):
    return all(set(left[g])==set(right[g]) and all(resource_quantity(left[g][k],k)==resource_quantity(right[g][k],k) for k in left[g]) for g in ('requests','limits'))


def resource_target(sts, values, owner):
    if not sts: fail('未找到已部署的分析站 StatefulSet，请先安装')
    meta=sts['metadata']; spec=sts['spec']; pod=spec['template']['spec']
    if meta.get('name')!=values['name'] or meta.get('annotations',{}).get(OWNER)!=owner or not meta.get('uid') or not meta.get('resourceVersion'):
        fail('工作负载归属或身份不匹配')
    strategy=spec.get('updateStrategy',{})
    if spec.get('replicas',1)!=1 or strategy.get('type','RollingUpdate')!='RollingUpdate' or strategy.get('rollingUpdate',{}).get('partition',0)!=0:
        fail('仅支持单实例、正常滚动更新的分析站')
    candidates=[(i,c) for i,c in enumerate(pod.get('containers',[])) if c.get('name')=='analytics']
    if len(candidates)!=1 or pod.get('nodeSelector',{}).get('kubernetes.io/hostname')!=values['node']:
        fail('分析站容器或固定节点不匹配')
    index,container=candidates[0]
    if not any(x.get('configMapRef',{}).get('name')==values['name']+'-config' for x in container.get('envFrom',[])):
        fail('分析站 ConfigMap 引用不匹配')
    if not any(x.get('name')=='data' and x.get('hostPath',{}).get('path')==values['host'] for x in pod.get('volumes',[])):
        fail('分析站数据卷不匹配')
    current=cpu_memory_resources(container.get('resources',{}))
    return index,container,current


def read_temporary_budget(sts):
    meta=sts['metadata']
    raw=meta.get('annotations',{}).get(TEMP_BUDGET)
    if raw is None: return None
    if not isinstance(raw,str) or len(raw)>8192: fail('临时预算记录格式异常，请人工核对')
    try:
        record=json.loads(raw)
        if record['version']!=1 or record['uid']!=meta['uid'] or not isinstance(record['at'],str):
            raise ValueError()
        for key in ('before','applied'):
            snapshot=record[key]
            if set(snapshot)!=set(('requests','limits')) or cpu_memory_resources(snapshot)!=snapshot:
                raise ValueError()
    except (ValueError,KeyError,TypeError,AttributeError):
        fail('临时预算记录格式或工作负载 UID 不匹配，请人工核对')
    return record


def show_budget_values(title, values):
    print(title)
    for key in ('requests','limits'):
        row=values[key]
        print('  '+key+': CPU '+row.get('cpu','未设置')+' · 内存 '+row.get('memory','未设置'))


def temporary_budget_patch(sts,index,container,current,desired,record,restore=False):
    # Only CPU and memory are replaced. Preserve ephemeral-storage, hugepages
    # and other resource keys, as well as all unrelated workload fields.
    updated=json.loads(json.dumps(container.get('resources',{})))
    for key in ('requests','limits'):
        if key in updated or desired[key]:
            group=updated.setdefault(key,{})
            for k in ('cpu','memory'): group.pop(k,None)
            group.update(desired[key])
            if not group: updated.pop(key,None)
    meta=sts['metadata']
    base='/spec/template/spec/containers/'+str(index)
    patch=[
        {'op':'test','path':'/metadata/uid','value':meta['uid']},
        {'op':'test','path':'/metadata/resourceVersion','value':meta['resourceVersion']},
        {'op':'test','path':base+'/name','value':'analytics'},
        {'op':'add','path':base+'/resources','value':updated},
    ]
    annotation='/metadata/annotations/'+TEMP_BUDGET.replace('~','~0').replace('/','~1')
    if restore:
        patch.append({'op':'remove','path':annotation})
    else:
        next_record={'version':1,'uid':meta['uid'],'at':datetime.now(timezone.utc).isoformat(),
                     'before':record['before'] if record else current,'applied':desired}
        patch.append({'op':'add','path':annotation,'value':json.dumps(next_record,ensure_ascii=False,separators=(',',':'))})
    return patch


def manage_resource_budget(a, values, owner):
    context,ns,name=a.context,a.namespace,values['name']
    sts=get(context,ns,'statefulset',name,missing=True)
    index,container,current=resource_target(sts,values,owner)
    record=read_temporary_budget(sts)
    drift=bool(record and not same_cpu_memory(current,record['applied']))
    print(f'资源预算目标：{context}/{ns}/{name} · 固定节点：{values["node"]}')
    show_budget_values('当前 StatefulSet 声明预算：',current)
    if record:
        show_budget_values('临时调整前的原始预算（保存在集群内）：',record['before'])
        print('临时预算记录：'+('存在外部修改，禁止自动覆盖' if drift else '已启用，可恢复'))
    else:
        print('临时预算记录：未启用')
    status=sts.get('status',{})
    print('滚动状态：'+('已确认就绪' if status.get('readyReplicas')==1 and status.get('currentRevision') and status.get('currentRevision')==status.get('updateRevision') else '尚未确认就绪，请查看 Pod 状态'))
    if not a.apply: return
    if drift: fail('CPU/内存已被其他操作修改，请人工核对；未覆盖现有配置')
    mode=a.resource_mode
    if mode=='restore':
        if not record: print('没有临时预算记录，无需恢复。');return
        desired=record['before']
    elif mode=='boost':
        desired={'requests':{'cpu':'2','memory':'4Gi'},'limits':{'cpu':'4','memory':'8Gi'}}
        if any(resource_quantity(current[g][k],k)>resource_quantity(desired[g][k],k) for g in current for k in current[g]):
            fail('当前预算已有项目高于推荐加速档，请选择自定义，避免意外降低资源')
    elif mode=='custom':
        desired={'requests':{'cpu':ask('CPU request',current['requests'].get('cpu','2')),
                             'memory':ask('内存 request',current['requests'].get('memory','4Gi'))},
                 'limits':{'cpu':ask('CPU limit',current['limits'].get('cpu','4')),
                           'memory':ask('内存 limit',current['limits'].get('memory','8Gi'))}}
    else:
        fail('请选择 boost、custom 或 restore')
    if mode!='restore':
        for k in ('cpu','memory'):
            if resource_quantity(desired['requests'][k],k)>resource_quantity(desired['limits'][k],k):
                fail('request 不能大于 limit')
        if same_cpu_memory(current,desired):
            print('资源预算未变化，无需重建。');return
    show_budget_values('拟提交预算：',desired)
    if 'cpu' in desired['limits'] and 'memory' in desired['limits']:
        cores=resource_quantity(desired['limits']['cpu'],'cpu')
        memory=resource_quantity(desired['limits']['memory'],'memory')
        print(f'历史导入理论上限（未扣除对客 API 预留）：DuckDB {min(32768,int(memory/2000000))} MB / {min(16,max(1,int(cores)))} 线程。')
    print('请确认节点有足够资源，并在 Portal 停止历史导入、暂停普通同步，等待账单/备份/恢复/PG 维护结束。')
    print('本操作会正常滚动重建分析站；不会修改 ConfigMap、Secret、镜像、数据卷或 Redis，也不会强制删除 Pod。')
    if ask('输入 RESOURCE-BUDGET 确认已暂停任务并提交')!='RESOURCE-BUDGET':
        fail('确认不匹配，未写入集群')
    patch=temporary_budget_patch(sts,index,container,current,desired,record,mode=='restore')
    args=('patch','statefulset',name,'--type=json','--patch',json.dumps(patch,ensure_ascii=False),'--request-timeout=30s')
    run(context,ns,*args,'--dry-run=server',description='预检临时资源预算')
    print(run(context,ns,*args,description='提交临时资源预算'),end='')
    print('预算变更已提交；正在检查滚动重建状态。')
    try:
        print(run(context,ns,'rollout','status','statefulset/'+name,'--timeout=120s',description='等待分析站重建'),end='')
        print('请刷新 Portal 核对实际容器预算，再从持久化断点继续历史导入。')
    except ConfigError:
        print('已提交但尚未确认新 Pod 就绪；请检查 Pod 事件和调度状态。不要重复提交或强制删除。')
        print('原始预算已写回模板，等待 Pod 生效。' if mode=='restore' else '原预算记录仍随临时配置保留，可在本菜单恢复。')


def interactive():
    target = restore_menu_target()
    selected = 1 if target else 0
    feedback = '已恢复上次配置目录（未连接或操作集群）。' if target else ''
    options=[('1','选择集群和配置目录'),('2','设置或修改部署配置'),('3','检查安装目标（不写集群）'),('4','安装或更新（提交前再次确认）'),('5','查看部署状态'),('6','卸载（保留数据和凭据）'),('7','查看镜像 PG root 密码'),('8','查看分析站管理员密码'),('9','检查 OSS 既有备份'),('10','启用 / 修复 K3s 在线配置授权'),('11','临时资源预算调整（历史导入）'),('0','退出')]
    while True:
        out=io.StringIO()
        with redirect_stdout(out):
            if feedback: print(feedback)
            show_menu_status(target)
        try:
            option = choose('Analytics Site / DuckDB K3s 安装向导',options,selected,header=out.getvalue())
            if option == '0':
                return
            if option is None:
                # Esc returns to this menu, never acts as an implicit exit.
                continue
            if option == '1':
                new_target = choose_menu_target()
                if new_target:
                    target = new_target
                    remember_menu_target(target)
                    selected = 1
                    feedback = '目标已选择，可继续设置部署配置。'
                continue
            actions = {'2':'setup','3':'install','4':'install','5':'status','6':'uninstall','10':'config-access','11':'resource-budget'}
            if target is None:
                target = choose_menu_target()
                if target is None: continue
            context, ns, path = target
            if option == '7':
                viewed=show_pg_root_password(target)
                feedback = '密码窗口已关闭，没有保存密码。' if viewed else '已取消，未读取密码。'
                continue
            if option=='8':
                viewed=show_admin_password(target)
                feedback='管理员密码窗口已关闭。' if viewed else '已取消查看。'
                continue
            if option=='9':
                feedback=offer_oss_restore(path,selected_local_values(target))
                continue
            if option != '2' and not (path/'profile.json').is_file():
                fail('请先设置部署配置')
            argv = [actions[option], '--context', context, '--namespace', ns, '--output', str(path)]
            if option == '10':
                out=io.StringIO()
                with redirect_stdout(out):
                    main(argv)
                mode=choose('K3s 在线配置授权',[('back','返回主菜单（仅检查）'),('repair','启用 / 修复授权（需再次确认）'),('embed','允许后台管理嵌入会话（只解除两项锁）')],header=out.getvalue())
                if mode=='repair':
                    main(argv+['--apply'])
                    feedback='授权操作结束，请在 Portal 核对在线配置连接。'
                elif mode=='embed':
                    main(argv+['--apply','--allow-embed-management'])
                    feedback='嵌入管理授权操作结束，请核对提示；如有修改，安全重启后在 Portal 配置。'
                else:
                    feedback='已完成只读授权检查，未写入集群。'
                selected=options.index(('10','启用 / 修复 K3s 在线配置授权'))
                if sys.stdin.isatty():
                    input('按 Enter 返回菜单…')
                continue
            if option == '11':
                out=io.StringIO()
                with redirect_stdout(out):
                    main(argv)
                mode=choose('临时资源预算调整',[('back','返回（只查看）'),('boost','加速导入：4 CPU / 8 GiB 上限'),('custom','自定义 CPU / 内存 requests 和 limits'),('restore','恢复临时调整前的预算')],header=out.getvalue())
                if mode not in (None,'back'):
                    main(argv+['--apply','--resource-mode',mode])
                    feedback='预算操作结束，请核对 Pod 状态和 Portal 实际资源。'
                else:
                    feedback='已完成只读预算检查，未写入集群。'
                selected=options.index(('11','临时资源预算调整（历史导入）'))
                if sys.stdin.isatty(): input('按 Enter 返回菜单…')
                continue
            if option == '2': argv.append('--wizard')
            if option in ('4','6'): argv.append('--apply')
            if option == '4' and choose('由脚本在已核实的本机节点准备数据目录？',[('no','不创建'),('yes','创建新的专用目录')])=='yes':
                argv.append('--prepare-local-path')
            main(argv)
            if option == '2':
                selected = 2  # 下一步默认选只读检查，不默认退出或安装。
                feedback = '草稿已保留，已返回主菜单；重新进入分步设置可继续。' if (path/'draft.json').exists() else '设置已保存，已返回主菜单。可继续修改或检查目标。'
                continue
            selected = 4 if option in ('4','5','6') else 2
            feedback = '操作已完成，可继续选择其他项目。'
        except EOFError:
            return
        except KeyboardInterrupt:
            print('\n已取消；若提交过部分资源，先查看状态。')
            return
        except ConfigError as error:
            print(f'操作未完成：{error}')
        except (OSError, KeyError, TypeError, ValueError):
            print('操作未完成：配置文件或集群信息无法读取。请检查权限和目标。')
        if sys.stdin.isatty():
            try: input('按 Enter 返回菜单…')
            except (EOFError,KeyboardInterrupt): return


def parse_installer_configmap(local):
    # The generated first document is a ConfigMap; values are JSON strings
    # on individual YAML lines, followed optionally by template comments.
    # Refuse malformed or incomplete parsing rather than silently skipping.
    local_data={}
    for line in local.splitlines():
        if line.strip()=='---':
            break
        if not line.startswith('  ANALYTICS_'):
            continue
        key, sep, value=line.strip().partition(':')
        if not sep or not re.fullmatch(r'ANALYTICS_[A-Z0-9_]+',key) or key in local_data:
            fail('安装配置模板无效，拒绝覆盖线上 ConfigMap')
        try:
            decoded, end=json.JSONDecoder().raw_decode(value.lstrip())
        except ValueError:
            fail('安装配置模板无效，拒绝覆盖线上 ConfigMap')
        tail=value.lstrip()[end:].strip()
        if not isinstance(decoded,str) or (tail and not tail.startswith('#')):
            fail('安装配置模板无效，拒绝覆盖线上 ConfigMap')
        local_data[key]=decoded
    if not local_data:
        fail('安装配置模板无效，拒绝覆盖线上 ConfigMap')
    return local_data


def check_live_configmap(local, live):
    local_data=parse_installer_configmap(local)
    if any(live.get('data',{}).get(key)!=value for key,value in local_data.items()):
        fail('线上 ConfigMap 已由 Portal 修改，与本地安装文件存在差异；拒绝覆盖。只需补权限请使用 config-access，版本升级请使用 Kuboard。')


def check_live_embed_policy(local, live):
    # Even before any Portal ConfigMap history exists, refuse to replay old
    # installer locks or clear an externally configured parent Origin.
    local_data=parse_installer_configmap(local)
    data=live.get('data',{})
    if (embed_lock_set(local_data.get(CONFIG_LOCK_KEY,'')) != embed_lock_set(data.get(CONFIG_LOCK_KEY,'')) or
            local_data.get(EMBED_LOCKS[1],'') != data.get(EMBED_LOCKS[1],'')):
        fail('线上部署锁定或嵌入 Origin 与本地安装文件不一致；拒绝整套覆盖。解除嵌入锁请使用第10项，镜像升级请使用 Kuboard。')


def main(argv=None):
    argv = sys.argv[1:] if argv is None else argv
    if not argv:
        return interactive()
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action',choices=('setup','install','status','uninstall','config-access','resource-budget'))
    parser.add_argument('--context',required=True,help='显式选择已核对的 kubeconfig context')
    parser.add_argument('--namespace',type=label,default='newapi-master')
    parser.add_argument('--output',type=Path,required=True,help='Git 仓库外的私密配置目录')
    parser.add_argument('--wizard',action='store_true',help=argparse.SUPPRESS)
    parser.add_argument('--pg-secret',help='仅 setup：明确授权读取的专用只读 DSN Secret')
    parser.add_argument('--pg-secret-key',default='SQL_DSN')
    parser.add_argument('--apply',action='store_true',help='显式提交 install/uninstall/config-access/resource-budget；默认不写集群')
    parser.add_argument('--prepare-local-path',action='store_true',help='install --apply：核对本机后创建新的专用 hostPath，不修改已存在的目录')
    parser.add_argument('--resource-mode',choices=('boost','custom','restore'),help='resource-budget --apply：加速、自定义、恢复原始预算')
    parser.add_argument('--allow-embed-management',action='store_true',help='config-access --apply：仅解除嵌入配置的两项部署锁，不启用嵌入、不重启')
    a=parser.parse_args(argv)
    if a.allow_embed_management and not (a.action=='config-access' and a.apply): fail('--allow-embed-management 仅用于 config-access --apply')
    if a.resource_mode and (a.action!='resource-budget' or not a.apply): fail('--resource-mode 仅用于 resource-budget --apply')
    if a.action=='resource-budget' and a.apply and not a.resource_mode: fail('提交预算必须指定 --resource-mode')
    path=private_dir(a.output)
    if a.pg_secret and a.action!='setup': fail('--pg-secret 仅用于 setup')
    if a.prepare_local_path and not (a.action=='install' and a.apply): fail('--prepare-local-path 仅用于 install --apply')
    if a.action=='setup':
        if a.apply: fail('setup 只写本地文件；配置后单独执行 install --apply')
        setup(a,path)
        return
    p=json.loads(private_read(path/'profile.json')); v=read_values(path,p)
    if (a.context,a.namespace)!=(p['context'],p['namespace']) or namespace_uid(a.context,a.namespace)!=p['namespace_uid']:
        fail('当前目标与保存的集群 context / namespace 身份不匹配')
    app,redis,settings=resources(v)
    name=v['name']; context=a.context; ns=a.namespace
    if a.action=='resource-budget':
        check_owner(context,ns,p['owner'],[('statefulset',name)])
        return manage_resource_budget(a,v,p['owner'])
    check_owner(context,ns,p['owner'],app+redis+settings)
    if a.action=='config-access':
        sts=get(context,ns,'statefulset',name)
        spec=sts['spec']['template']['spec']
        containers=[c for c in spec.get('containers',[]) if c['name']=='analytics']
        if sts['spec'].get('replicas',1)!=1 or len(containers)!=1 or not any(x.get('configMapRef',{}).get('name')==name+'-config' for x in containers[0].get('envFrom',[])):
            fail('工作负载不是预期单实例分析站或 ConfigMap 引用不一致')
        if spec.get('serviceAccountName','default') not in ('default','',name+'-config-access'):
            fail('已配置其他 ServiceAccount，请人工核对，拒绝覆盖')
        live_config=get(context,ns,'configmap',name+'-config')
        if a.allow_embed_management:
            return allow_embed_management(context,ns,name,p['owner'],live_config,containers[0])
        embed_configmap_status(live_config,ns,name,p['owner'])
        rbac_ok,template_ok,pod_ready=config_access_status(context,ns,name,p['owner'],sts)
        if rbac_ok and template_ok:
            print('声明授权与模板已正确，无需重复修改。'+('请到 Portal 检查连接。' if pod_ready else '请等待当前 Pod 就绪；不强制删除 Pod。'))
            return
        desired=config_access_spec(name)
        patch={'metadata':{'resourceVersion':sts['metadata']['resourceVersion']},'spec':{'template':{'spec':desired}}}
        objects=json.dumps({'apiVersion':'v1','kind':'List','items':config_access_resources(ns,name,p['owner'])})
        if not a.apply:
            print('预览：仅补充专用 ServiceAccount/Role/RoleBinding 和本 StatefulSet Pod 模板；不会覆盖 ConfigMap/Secret/镜像。'+('模板变更将滚动重建。' if not template_ok else '仅修复 RBAC，无需修改 Pod 模板。'))
            return
        print('请先暂停分析站同步，等待账单、备份及维护任务结束。'+('本操作会正常重建分析站。' if not template_ok else '本次仅修复 RBAC。'))
        if ask('输入 CONFIG-ACCESS 确认')!='CONFIG-ACCESS': fail('确认不匹配，未写入集群')
        flags=('apply','--server-side','--field-manager=analytics-site-config-access','--request-timeout=30s')
        if not rbac_ok:
            run(context,ns,*flags,'--dry-run=server','-f','-',stdin=objects,description='检查专用授权')
        if not template_ok:
            run(context,ns,'patch','statefulset',name,'--type=strategic','--patch',json.dumps(patch),'--dry-run=server','--request-timeout=30s',description='检查 Pod 授权模板')
        if not rbac_ok:
            print(run(context,ns,*flags,'-f','-',stdin=objects,description='提交专用授权'),end='')
        if not template_ok:
            print(run(context,ns,'patch','statefulset',name,'--type=strategic','--patch',json.dumps(patch),'--request-timeout=30s',description='提交 Pod 授权模板'),end='')
        print('授权已提交；'+('等待 StatefulSet 正常滚动重建，再' if not template_ok else '无需重复重建，')+'在 Portal 系统设置核对连接。')
        return
    if a.action=='status':
        print(f'分析站镜像版本（本地配置）：{image_version(v["image"])}')
        for kind,item in app+redis:
            print(run(context,ns,'get',kind,item,'--ignore-not-found','-o','wide',description='检查状态'),end='')
        print(run(context,ns,'get','pods','-l','app='+name,'-o','wide',description='检查分析站 Pod'),end='')
        return
    if a.action=='install':
        if a.apply:
            live_sts=get(context,ns,'statefulset',name,missing=True)
            if live_sts and TEMP_BUDGET in live_sts.get('metadata',{}).get('annotations',{}):
                fail('存在临时资源预算；请先用主菜单第11项恢复原始预算，避免安装覆盖')
        # Never replay stale installer defaults over Portal changes.
        live=get(context,ns,'configmap',name+'-config',missing=True)
        if live:
            local_settings=private_read(path/'settings.yaml').decode()
            check_live_embed_policy(local_settings,live)
            if live.get('metadata',{}).get('annotations',{}).get('analytics-site/config-history-v1'):
                check_live_configmap(local_settings,live)
        if (path/'draft.json').exists(): fail('有未生成 YAML 的设置草稿，请先在分步设置中生成部署文件')
        if v['host']!=HOST_PATH: fail('当前数据路径不是固定 hostPath；请先完成单写者存储迁移')
        for filename in FILES:
            if digest(private_read(path/filename))!=p['checksums'][filename]: fail('部署文件改动，请重新运行 setup 生成')
    if not a.apply:
        print(f'未写入集群：{a.action} {context}/{ns}/{name}；核对后加 --apply。')
        return
    print(f'操作目标：{context}/{ns}/{name}')
    if a.action=='install':
        print(f'待部署的分析站镜像版本：{image_version(v["image"])}')
        print('分析站将使用固定 NodePort 32004；先确认端口未占用且节点防火墙只允许管理网段。')
        confirmation='APPLY'
    else:
        print('卸载前请暂停分析站并等待所有任务结束。')
        confirmation='UNINSTALL'
    if ask(f'输入 {confirmation} 确认')!=confirmation:
        fail('确认不匹配，未写入集群')
    if a.action=='install':
        if a.prepare_local_path: prepare_host(context,ns,v)
        flags=('apply','--server-side','--field-manager=analytics-site-installer','--request-timeout=30s')
        for filename in FILES:
            if filename=='redis-rendered.yaml' and not redis: continue
            run(context,ns,*flags,'--dry-run=server','-f',str(path/filename),description='检查 '+filename)
        for filename in FILES:
            if filename=='redis-rendered.yaml' and not redis: continue
            print(run(context,ns,*flags,'-f',str(path/filename),description='提交 '+filename),end='')
            if filename=='redis-rendered.yaml':
                print(run(context,ns,'rollout','status','deployment/'+name+'-redis','--timeout=120s',description='等待独立 Redis'),end='')
        print('资源已提交。分析站保持首次暂停；请用 status 检查，并确认快照和只读来源后再接流。空仓库未就绪时先使用 Pod port-forward。')
        return
    # 先等待单写者退出，再移除其他服务。永远不删除 namespace、配置、凭据或数据卷。
    for kind,item in app+redis:
        print(run(context,ns,'delete',kind,item,'--ignore-not-found','--cascade=foreground','--wait=true','--timeout=120s',description='卸载本安装资源'),end='')
    print('已卸载归属本安装的工作负载和服务。保留 ConfigMap、Secrets、宿主数据与外部依赖。')


if __name__ == '__main__':
    try:
        main()
    except (EOFError, KeyboardInterrupt):
        sys.exit('已取消；若提交过部分资源，先运行 status 核对。')
    except ConfigError as e:
        sys.exit(str(e))
    except ValueError:
        # JSON、URL、数字解析异常可能含输入值，不原样输出。
        sys.exit('配置或集群响应格式错误')
    except (OSError, KeyError, TypeError):
        sys.exit('无法读取所需文件或集群字段；请核对权限、路径及本机工具。')
