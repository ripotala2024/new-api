#!/usr/bin/env python3
"""安装脚本的本地回归测试；kubectl 完全由夹具替代。"""
import hashlib
import contextlib
import io
from argparse import Namespace
from urllib.parse import urlsplit
import json
import base64
import os
from pathlib import Path
import runpy
import stat
import subprocess
import sys
import tempfile
import unittest

BASE = Path(__file__).resolve().parent
FIXTURE = '''#!/usr/bin/env python3
import json, os, sys
from pathlib import Path
args=sys.argv[1:]
if args==['config','get-contexts','-o','name']:
    print('fixture-context')
    sys.exit(0)
assert args[:4]==['--context','fixture-context','--namespace','newapi-master'], args
verb, *rest=args[4:]
with open(os.environ['KUBECTL_TEST_LOG'],'a') as f: f.write(json.dumps([verb,*rest])+'\\n')
if verb=='get' and rest[0]=='namespace': print(json.dumps({'metadata':{'uid':'fixture-ns'}}))
if verb=='get' and rest[0]=='nodes': print(json.dumps({'items':[{'metadata':{'labels':{'kubernetes.io/hostname':'fixture-node'}},'spec':{}}]}))
if verb=='get' and rest[0]=='service' and rest[1]=='postgres': print(json.dumps({'spec':{'type':'NodePort','selector':{'app':'postgres'},'ports':[{'port':5432,'nodePort':30432}]}}))
if verb=='get' and rest[0]=='statefulset' and os.getenv('KUBECTL_TEST_COLLISION'): print('analytics-site|someone-else')
if verb=='apply' and os.getenv('KUBECTL_TEST_APPLY_CONFLICT'):
    print('Apply failed with 1 conflict: .data.ANALYTICS_PG_MAINTENANCE_ENABLED fixture-sensitive',file=sys.stderr)
    sys.exit(1)
'''


class InstallationTest(unittest.TestCase):
    def test_analytics_probe_tolerances(self):
        template=(BASE/'statefulset.yaml').read_text()
        self.assertIn('periodSeconds: 5\n          timeoutSeconds: 5\n          failureThreshold: 60',template)
        self.assertIn('periodSeconds: 15\n          timeoutSeconds: 10\n          failureThreshold: 6',template)
        self.assertIn('periodSeconds: 10\n          timeoutSeconds: 5\n          failureThreshold: 3',template)

    def test_configuration_and_install_lifecycle(self):
        with tempfile.TemporaryDirectory() as temp:
            root=Path(temp)
            fixture=root/'kubectl'; fixture.write_text(FIXTURE); fixture.chmod(0o700)
            log=root/'log'; output=root/'private'
            env={**os.environ,'HOME':str(root),'PATH':str(root)+':'+os.environ['PATH'],'KUBECTL_TEST_LOG':str(log)}
            def run(action, *opts, inputs='', extra=None):
                return subprocess.run([sys.executable,'-I',str(BASE/'install.py'),action,'--context','fixture-context','--output',str(output),*opts],input=inputs,env=env| (extra or {}),text=True,capture_output=True,check=False)
            image='registry.svc/analytics:v0.1.3@sha256:'+'a'*64
            entries=['','', 'fixture', '测试账单环境', '', image, '', '', '', '', '', '', '', 'fixture-pg-password', 'READONLY', '', '', '', '']
            result=run('setup',inputs='\n'.join(entries)+'\n')
            self.assertEqual(result.returncode,0,result.stderr)
            self.assertNotIn('fixture-pg-password',result.stdout+result.stderr)
            self.assertEqual(stat.S_IMODE(output.stat().st_mode),0o700)
            for f in output.iterdir(): self.assertEqual(stat.S_IMODE(f.stat().st_mode),0o600)
            values=json.loads((output/'values.json').read_text())
            self.assertIn('postgres.newapi-master.svc:5432/',values['dsn'])
            menu=subprocess.run([sys.executable,'-I',str(BASE/'install.py')],input=f'1\n1\n\n{output}\n0\n',env=env,text=True,capture_output=True,check=False)
            self.assertEqual(menu.returncode,0,menu.stderr)
            self.assertIn('PG：未设置',menu.stdout)
            self.assertIn('PG：已设置（凭据隐藏）',menu.stdout)
            self.assertIn('测试账单环境',menu.stdout)
            self.assertIn('分析站镜像版本（本地配置）：v0.1.3',menu.stdout)
            self.assertNotIn('@sha256:',menu.stdout)
            self.assertNotIn('fixture-pg-password',menu.stdout+menu.stderr)
            self.assertNotIn(values['admin'],menu.stdout+menu.stderr)
            self.assertNotIn('30432',values['dsn'])
            self.assertEqual(urlsplit(values['dsn']).query,'sslmode=disable')
            self.assertIn('ANALYTICS_INSECURE_HTTP: "0"',(output/'settings.yaml').read_text())
            settings_text=(output/'settings.yaml').read_text()
            self.assertIn('ANALYTICS_AUTO_WARM_ENABLED: "1"',settings_text)
            self.assertIn('ANALYTICS_HISTORY_CACHE_TTL_SECONDS: "2592000"',settings_text)
            locked=next(line for line in settings_text.splitlines() if line.strip().startswith('ANALYTICS_CONFIG_LOCKED:'))
            self.assertNotIn('ANALYTICS_AUTO_WARM_ENABLED',locked)
            self.assertNotIn('ANALYTICS_EMBED_SKEY_SECRET',locked)
            self.assertNotIn('ANALYTICS_EMBED_PARENT_ORIGIN',locked)
            self.assertIn('ANALYTICS_EMBED_PARENT_ORIGIN: ""',settings_text)
            self.assertTrue(values['embed_management'])
            self.assertIn('ANALYTICS_ENVIRONMENT_NAME: "测试账单环境"',(output/'settings.yaml').read_text())
            self.assertIn('analytics-site-config',(output/'app.yaml').read_text())
            settings_hash=hashlib.sha256((output/'settings.yaml').read_bytes()).hexdigest()
            self.assertIn(f'analytics-site/settings-checksum: "{settings_hash}"',(output/'app.yaml').read_text())
            self.assertIn('nodePort: 32004',(output/'app.yaml').read_text())
            self.assertIn('requests: {cpu: "200m"',(output/'app.yaml').read_text())
            self.assertEqual(values['host'],'/data/analytics-site')
            self.assertIn('path: "/data/analytics-site"',(output/'app.yaml').read_text())
            self.assertIn(f'image: "{image}"',(output/'app.yaml').read_text())
            status=run('status')
            self.assertEqual(status.returncode,0,status.stderr)
            self.assertIn('分析站镜像版本（本地配置）：v0.1.3',status.stdout)
            log.write_text('')
            self.assertEqual(run('install').returncode,0)
            self.assertNotIn('"apply"',log.read_text())
            result=run('install','--apply',inputs='APPLY\n',extra={'KUBECTL_TEST_APPLY_CONFLICT':'1'})
            self.assertNotEqual(result.returncode,0)
            self.assertIn('Kubernetes 字段归属冲突：ANALYTICS_PG_MAINTENANCE_ENABLED',result.stderr)
            self.assertNotIn('fixture-sensitive',result.stdout+result.stderr)
            self.assertTrue(all('--dry-run=server' in c for c in map(json.loads,log.read_text().splitlines()) if c[0]=='apply'))
            result=run('install','--apply',inputs='APPLY\n')
            self.assertEqual(result.returncode,0,result.stderr)
            self.assertIn('操作目标：fixture-context/newapi-master/analytics-site',result.stdout)
            self.assertIn('待部署的分析站镜像版本：v0.1.3',result.stdout)
            calls=[json.loads(line) for line in log.read_text().splitlines()]
            self.assertEqual([Path(c[-1]).name for c in calls if c[0]=='apply' and '--dry-run=server' not in c], ['settings.yaml','redis-rendered.yaml','app.yaml'])
            denied=run('uninstall','--apply',extra={'KUBECTL_TEST_COLLISION':'1'})
            self.assertNotEqual(denied.returncode,0)
            self.assertIn('拒绝覆盖或删除',denied.stderr)
            log.write_text('')
            result=run('uninstall','--apply',inputs='uninstall\n')
            self.assertNotEqual(result.returncode,0)
            self.assertIn('确认不匹配，未写入集群',result.stderr)
            self.assertNotIn('"delete"',log.read_text())
            result=run('uninstall','--apply',inputs='UNINSTALL\n')
            self.assertEqual(result.returncode,0,result.stderr)
            self.assertIn('操作目标：fixture-context/newapi-master/analytics-site',result.stdout)
            self.assertIn('卸载前请暂停分析站并等待所有任务结束',result.stdout)
            deletes=[json.loads(x) for x in log.read_text().splitlines() if x.startswith('["delete"')]
            self.assertEqual(deletes[0][1:3],['statefulset','analytics-site'])
            self.assertTrue(all(v[1] not in ('secret','configmap','namespace','pvc') for v in deletes))

    def test_live_configmap_drift_fails_closed(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        check=helpers['check_live_configmap']
        live={'data':{'ANALYTICS_START_PAUSED':'1','ANALYTICS_ENVIRONMENT_NAME':'测试站'}}
        check('data:\n  ANALYTICS_START_PAUSED: "1" # comment\n  ANALYTICS_ENVIRONMENT_NAME: "测试站"\n---\n', live)
        for bad in ('data:\n  ANALYTICS_START_PAUSED: "0"\n',
                    'data:\n  ANALYTICS_START_PAUSED: broken\n',
                    'data:\n  ANALYTICS_START_PAUSED: "1" trailing\n',
                    'data:\n  ANALYTICS_START_PAUSED: "1"\n  ANALYTICS_START_PAUSED: "1"\n',
                    'data:\n'):
            with self.assertRaises(helpers['ConfigError']):
                check(bad, live)

    def test_config_access_menu_checks_before_apply(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        menu=helpers['interactive']; env=menu.__globals__
        with tempfile.TemporaryDirectory() as directory:
            path=Path(directory); (path/'profile.json').touch()
            calls=[]; replies=iter(('10','back','10','repair','0'))
            def choose(title,options,default=0,header=''):
                if title.startswith('K3s 在线'):
                    self.assertIn('授权检查',header)
                return next(replies)
            def action(argv):
                calls.append(argv)
                print('授权检查')
            env['choose']=choose
            env['restore_menu_target']=lambda:('fixture','newapi-master',path)
            env['show_menu_status']=lambda target: None
            env['main']=action
            menu()
        self.assertEqual([a[0] for a in calls],['config-access','config-access','config-access'])
        self.assertTrue(all('--apply' not in a for a in calls[:2]))
        self.assertIn('--apply',calls[2])

    def test_embed_lock_policy_new_and_existing(self):
        h=runpy.run_path(str(BASE/'install.py'))
        template=(BASE/'configmap.yaml').read_text()
        parse=h['parse_installer_configmap']
        names=set(h['EMBED_LOCKS'])
        original=parse(template)
        self.assertFalse(names & h['embed_lock_set'](original[h['CONFIG_LOCK_KEY']]))
        locked=parse(h['embed_lock_policy'](template,False))
        self.assertEqual(h['embed_lock_set'](locked[h['CONFIG_LOCK_KEY']]),h['embed_lock_set'](original[h['CONFIG_LOCK_KEY']])|names)
        unlocked=parse(h['embed_lock_policy'](h['embed_lock_policy'](template,False),True))
        self.assertEqual(unlocked,original)
        self.assertEqual(unlocked['ANALYTICS_EMBED_PARENT_ORIGIN'],'')
        h['check_live_embed_policy'](template,{'data':original})
        with self.assertRaises(h['ConfigError']):
            h['check_live_embed_policy'](template,{'data':locked})
        with self.assertRaises(h['ConfigError']):
            h['check_live_embed_policy'](template,{'data':{**original,'ANALYTICS_EMBED_PARENT_ORIGIN':'https://ops.example.test'}})

    def test_embed_unlock_is_scoped_and_explicit(self):
        h=runpy.run_path(str(BASE/'install.py'))
        fn=h['allow_embed_management']; env=fn.__globals__
        key=h['CONFIG_LOCK_KEY']; ns,name,owner='fixture','app','owner'
        raw='ANALYTICS_ADMIN_PASSWORD, ANALYTICS_EMBED_SKEY_SECRET,ANALYTICS_REDIS_URL,ANALYTICS_EMBED_PARENT_ORIGIN'
        live={'metadata':{'name':name+'-config','namespace':ns,'uid':'fixture-uid','resourceVersion':'17','annotations':{h['OWNER']:owner}},'data':{key:raw,'ANALYTICS_EMBED_PARENT_ORIGIN':'https://ops.example.test','ANALYTICS_INSECURE_HTTP':'0'}}
        container={'envFrom':[{'configMapRef':{'name':name+'-config'}}],
                   'env':[{'name':'ANALYTICS_CONFIG_MASTER_KEY','valueFrom':{'secretKeyRef':{'name':'app-secret','key':'ANALYTICS_CONFIG_MASTER_KEY'}}}]}
        calls=[]
        def run(context,namespace,*args,**kwargs):
            calls.append(args)
            if '--dry-run=server' not in args:
                patch=json.loads(args[args.index('--patch')+1])
                live['data'][key]=patch[-1]['value']
            return 'ok'
        env['run']=run
        env['get']=lambda context,namespace,kind,item:live
        env['ask']=lambda *args:'no'
        with contextlib.redirect_stdout(io.StringIO()):
            with self.assertRaises(h['ConfigError']):
                fn('ctx',ns,name,owner,live,container)
            self.assertEqual(calls,[])
            env['ask']=lambda *args:'EMBED-MANAGE'
            fn('ctx',ns,name,owner,live,container)
            self.assertEqual(len(calls),2)
            self.assertIn('--dry-run=server',calls[0])
            self.assertNotIn('--dry-run=server',calls[1])
            patch=json.loads(calls[1][calls[1].index('--patch')+1])
            self.assertEqual(patch[0],{'op':'test','path':'/metadata/uid','value':'fixture-uid'})
            self.assertEqual(patch[1]['value'],'17')
            self.assertEqual(patch[2]['value'],raw)
            self.assertEqual(patch[3]['value'],'ANALYTICS_ADMIN_PASSWORD,ANALYTICS_REDIS_URL')
            self.assertTrue(all(c[:3]==('patch','configmap','app-config') for c in calls))
            self.assertEqual(live['data']['ANALYTICS_EMBED_PARENT_ORIGIN'],'https://ops.example.test')
            calls.clear()
            fn('ctx',ns,name,owner,live,container)
            self.assertEqual(calls,[])
            live['data'][key]=raw
            for invalid in ({**live,'immutable':True},{**live,'data':{**live['data'],'ANALYTICS_INSECURE_HTTP':'1'}}):
                with self.assertRaises(h['ConfigError']):
                    fn('ctx',ns,name,owner,invalid,container)
            with self.assertRaises(h['ConfigError']):
                fn('ctx',ns,name,owner,live,{**container,'envFrom':[]})
            with self.assertRaises(h['ConfigError']):
                fn('ctx',ns,name,owner,live,{**container,'env':[]})
            self.assertEqual(calls,[])

    def test_embed_unlock_menu_checks_before_apply(self):
        h=runpy.run_path(str(BASE/'install.py'))
        menu=h['interactive']; env=menu.__globals__
        with tempfile.TemporaryDirectory() as directory:
            path=Path(directory); (path/'profile.json').touch()
            calls=[]; replies=iter(('10','embed','0'))
            env['choose']=lambda *args,**kwargs:next(replies)
            env['restore_menu_target']=lambda:('fixture','newapi-master',path)
            env['show_menu_status']=lambda target:None
            env['main']=lambda argv:calls.append(argv)
            menu()
        self.assertEqual(len(calls),2)
        self.assertNotIn('--apply',calls[0])
        self.assertNotIn('--allow-embed-management',calls[0])
        self.assertIn('--apply',calls[1])
        self.assertIn('--allow-embed-management',calls[1])

    def test_config_access_status_checks_template_and_exact_rbac(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        fn=helpers['config_access_status']; env=fn.__globals__
        ns,name,owner='fixture','app','owner'
        desired=helpers['config_access_spec'](name)
        objects=dict(zip(('serviceaccount','role','rolebinding'),helpers['config_access_resources'](ns,name,owner)))
        objects['pod']={'spec':desired,'status':{'conditions':[{'type':'Ready','status':'True'}]}}
        env['get']=lambda context,namespace,kind,item,missing=False:objects.get(kind)
        sts={'spec':{'template':{'spec':desired}}}
        with contextlib.redirect_stdout(io.StringIO()):
            self.assertEqual(fn('ctx',ns,name,owner,sts),(True,True,True))
            objects['role']['rules'].append({'resources':['secrets'],'verbs':['get']})
            self.assertEqual(fn('ctx',ns,name,owner,sts),(False,True,True))

    def test_temporary_resource_budget_preserves_original_and_other_resources(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        original={'requests':{'cpu':'200m','memory':'1Gi','ephemeral-storage':'128Mi'},
                  'limits':{'cpu':'1','memory':'1Gi','ephemeral-storage':'512Mi'}}
        uid='fixture-uid'
        container={'name':'analytics','image':'existing-image','resources':original}
        sts={'metadata':{'uid':uid,'resourceVersion':'17','annotations':{helpers['OWNER']:'owner'}}}
        current=helpers['cpu_memory_resources'](original)
        desired={'requests':{'cpu':'2','memory':'4Gi'},'limits':{'cpu':'4','memory':'8Gi'}}
        patch=helpers['temporary_budget_patch'](sts,0,container,current,desired,None)
        self.assertEqual(patch[1],{'op':'test','path':'/metadata/resourceVersion','value':'17'})
        self.assertEqual(patch[3]['value']['limits']['ephemeral-storage'],'512Mi')
        self.assertEqual(patch[3]['value']['requests']['memory'],'4Gi')
        record=json.loads(patch[4]['value'])
        self.assertEqual(record['before'],current)
        sts['metadata']['annotations'][helpers['TEMP_BUDGET']]=patch[4]['value']
        self.assertEqual(helpers['read_temporary_budget'](sts),record)
        self.assertTrue(helpers['same_cpu_memory'](desired,{'requests':{'cpu':'2000m','memory':'4096Mi'},'limits':desired['limits']}))
        container['resources']=patch[3]['value']
        bigger={'requests':{'cpu':'4','memory':'8Gi'},'limits':{'cpu':'8','memory':'16Gi'}}
        more=helpers['temporary_budget_patch'](sts,0,container,desired,bigger,record)
        self.assertEqual(json.loads(more[4]['value'])['before'],current)
        restored=helpers['temporary_budget_patch'](sts,0,container,desired,current,record,True)
        self.assertEqual(restored[3]['value'],original)
        self.assertEqual(restored[4]['op'],'remove')
        self.assertFalse(helpers['same_cpu_memory'](current,desired))

    def test_temporary_resource_budget_refuses_drift_and_previews_before_write(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        action=helpers['manage_resource_budget']; env=action.__globals__
        values={'name':'app','node':'fixture-node','host':'/data/analytics-site'}
        current={'requests':{'cpu':'200m','memory':'1Gi'},'limits':{'cpu':'1','memory':'1Gi'}}
        container={'name':'analytics','resources':current,'envFrom':[{'configMapRef':{'name':'app-config'}}]}
        sts={'metadata':{'name':'app','uid':'fixture-uid','resourceVersion':'17','annotations':{helpers['OWNER']:'owner'}},
             'spec':{'replicas':1,'template':{'spec':{'containers':[container],'nodeSelector':{'kubernetes.io/hostname':'fixture-node'},'volumes':[{'name':'data','hostPath':{'path':values['host']}}]}}}}
        env['get']=lambda *args,**kwargs:sts
        calls=[]
        def run(context,ns,*args,**kwargs):
            calls.append(args)
            return 'ok\n'
        env['run']=run
        env['ask']=lambda *args,**kwargs:'RESOURCE-BUDGET'
        a=Namespace(context='fixture',namespace='newapi-master',apply=False,resource_mode=None)
        with contextlib.redirect_stdout(io.StringIO()):
            action(a,values,'owner')
            self.assertEqual(calls,[])
            a.apply=True; a.resource_mode='boost'
            action(a,values,'owner')
        self.assertEqual([c[0] for c in calls],['patch','patch','rollout'])
        self.assertIn('--dry-run=server',calls[0])
        self.assertNotIn('--dry-run=server',calls[1])
        patch=json.loads(calls[1][calls[1].index('--patch')+1])
        sts['metadata']['annotations'][helpers['TEMP_BUDGET']]=patch[4]['value']
        container['resources']=patch[3]['value']
        container['resources']['limits']['cpu']='6'
        calls.clear(); a.resource_mode='restore'
        with contextlib.redirect_stdout(io.StringIO()),self.assertRaises(helpers['ConfigError']):
            action(a,values,'owner')
        self.assertEqual(calls,[])

    def test_temporary_resource_budget_menu_preview_before_apply(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        menu=helpers['interactive']; env=menu.__globals__
        with tempfile.TemporaryDirectory() as directory:
            path=Path(directory); (path/'profile.json').touch()
            calls=[]; replies=iter(('11','back','11','boost','11','restore','0'))
            env['choose']=lambda *args,**kwargs:next(replies)
            env['restore_menu_target']=lambda:('fixture','newapi-master',path)
            env['show_menu_status']=lambda target: None
            env['main']=lambda argv:calls.append(argv)
            menu()
        self.assertEqual(len(calls),5)
        self.assertTrue(all(a[0]=='resource-budget' for a in calls))
        self.assertTrue(all('--apply' not in calls[i] for i in (0,1,3)))
        self.assertEqual(calls[2][-3:],['--apply','--resource-mode','boost'])
        self.assertEqual(calls[4][-3:],['--apply','--resource-mode','restore'])

    def test_config_access_is_name_scoped(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        items=helpers['config_access_resources']('test-ns','custom-app','fixture-owner')
        self.assertEqual([o['kind'] for o in items],['ServiceAccount','Role','RoleBinding'])
        self.assertEqual(items[1]['rules'],[
            {'apiGroups':[''],'resources':['configmaps'],'resourceNames':['custom-app-config'],'verbs':['get','patch']},
            {'apiGroups':[''],'resources':['pods'],'resourceNames':['custom-app-0'],'verbs':['get','delete']}])
        spec=helpers['config_access_spec']('custom-app')
        self.assertEqual(spec['serviceAccountName'],'custom-app-config-access')
        self.assertFalse(spec['automountServiceAccountToken'])
        self.assertNotIn('image',spec['containers'][0])
        self.assertEqual(spec['volumes'][0]['projected']['sources'][0]['serviceAccountToken']['expirationSeconds'],3600)

    def test_discover_and_reuse_redis_without_touching_used_database(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        fn=helpers['shared_redis_settings']; env=fn.__globals__
        svc={'spec':{'ports':[{'port':6379,'protocol':'TCP','nodePort':0}]}}
        a=Namespace(context='fixture',namespace='newapi-master')
        source='redis://:fixture-secret@redis:6379/0'
        choices=[]
        def choose(title, options, default=0):
            choices.append([key for key,_ in options])
            return '2' if len(choices)==1 else 'yes'
        env['choose']=choose
        env['redis_inventory']=lambda *_:(6379,16,{0,1})
        out=io.StringIO()
        with contextlib.redirect_stdout(out):
            url=fn(a,{'redis':svc},source)
        self.assertEqual(urlsplit(url).path,'/2')
        self.assertEqual(urlsplit(url).port,6379)
        self.assertNotIn('0',choices[0])
        self.assertNotIn('1',choices[0])
        self.assertNotIn('fixture-secret',out.getvalue())
        env['redis_inventory']=lambda *_:(0,16,set())
        with contextlib.redirect_stdout(io.StringIO()):
            self.assertIsNone(fn(a,{'redis':svc},source))
        with contextlib.redirect_stdout(io.StringIO()):
            self.assertIsNone(fn(a,{},source))

    def test_local_redis_discovery_when_new_api_uses_cloud_redis(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        fn=helpers['local_redis_settings']; env=fn.__globals__
        a=Namespace(context='fixture',namespace='newapi-master',wizard=True)
        source='redis://:cloud-secret@fixture.redis.rds.aliyuncs.com:6379/0'
        svc={'spec':{'selector':{'app':'redis'},'ports':[{'port':6379}],'clusterIP':'10.43.1.20'}}
        services={'redis':svc,'analytics-site-redis':svc,'postgres':{'spec':{'ports':[{'port':5432}]}}}
        find=helpers['local_redis_candidates']
        self.assertEqual(find(services,a.namespace,source,'analytics-site-redis'),[('redis',6379)])
        self.assertEqual(find(services,a.namespace,'redis://:x@redis:6379/0','analytics-site-redis'),[])
        self.assertEqual(find(services,a.namespace,'redis://:x@10.43.1.20:6379/0','analytics-site-redis'),[])
        self.assertEqual(find(services,a.namespace,None,'analytics-site-redis'),[('redis',6379)])
        container={'name':'redis','env':[{'name':'REDIS_PASSWORD','valueFrom':{'secretKeyRef':{'name':'local-redis-secret','key':'password'}}}]}
        app={'spec':{'template':{'metadata':{'labels':{'app':'redis'}},'spec':{'containers':[container]}}}}
        calls=[]
        def get(ctx,ns,*what,missing=False):
            self.assertEqual(ns,a.namespace)
            calls.append(what)
            if what==('service','redis'): return svc
            if what==('deployment','redis'): return app
            if what==('secret','local-redis-secret'): return {'data':{'password':base64.b64encode(b'local:secret@123').decode()}}
            if what==('endpointslices','-l','kubernetes.io/service-name=redis'):
                return {'items':[{'endpoints':[{'conditions':{'ready':True},'targetRef':{'kind':'Pod','name':'redis-fixture'}}],'ports':[{'port':6379}]}]}
            self.fail('unexpected Kubernetes read: '+str(what))
        env['get']=get
        replies=iter(('redis','discover','2','yes'))
        choices=[]
        def choose(title,options,default=0,header=''):
            choices.append([key for key,_ in options])
            return next(replies)
        env['choose']=choose
        def run(ctx,ns,*cmd,description,stdin=None):
            self.assertEqual(cmd[:5],('exec','-i','pod/redis-fixture','-c','redis'))
            self.assertEqual(stdin,'local:secret@123\n\n')
            self.assertNotIn('local:secret@123',' '.join(cmd))
            self.assertNotIn('cloud-secret',' '.join(cmd))
            shell=cmd[8]
            self.assertIn('CONFIG GET port\n',shell)
            self.assertIn('CONFIG GET databases\n',shell)
            self.assertIn('INFO keyspace',shell)
            self.assertNotIn('CONFIG SET',shell)
            self.assertNotIn('FLUSH',shell)
            return 'port\n6379\ndatabases\n16\n# Keyspace\ndb0:keys=1,expires=0\ndb1:keys=10,expires=0\n# Replication\nrole:master\n# Cluster\ncluster_enabled:0\n'
        env['run']=run
        out=io.StringIO()
        with contextlib.redirect_stdout(out):
            url,reason=fn(a,[('redis',6379)],source)
        self.assertEqual(reason,'')
        self.assertEqual(urlsplit(url).hostname,'redis.newapi-master.svc')
        self.assertEqual(urlsplit(url).path,'/2')
        self.assertEqual(urlsplit(url).password,'local%3Asecret%40123')
        self.assertNotIn('0',choices[2])
        self.assertNotIn('1',choices[2])
        self.assertNotIn('local:secret@123',out.getvalue())
        self.assertNotIn('cloud-secret',out.getvalue())
        self.assertEqual([c for c in calls if c[0]=='secret'],[('secret','local-redis-secret')])

    def test_redis_wizard_offers_local_service_and_retains_manual_fallback(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        session=helpers['SetupSession'].__new__(helpers['SetupSession'])
        session.a=Namespace(context='fixture',namespace='newapi-master',wizard=True)
        session.values={'name':'analytics-site'}
        session.previous=None
        session.completed={'identity'}
        session.hints=({'redis':{'spec':{'selector':{'app':'redis'},'ports':[{'port':6379}]}}},
                       {'REDIS_CONN_STRING':'redis://:cloud-secret@cloud.example/0'})
        env=session.edit_redis.__globals__
        picked=[]
        replies=iter(('local','local'))
        def choose(title,options,default=0,header=''):
            self.assertEqual(title,'缓存方式')
            self.assertEqual([key for key,_ in options],['local','existing','bundled'])
            self.assertEqual(options[default][0],'local')
            picked.append(header)
            return next(replies)
        env['choose']=choose
        results=iter(((None,'只读校验失败'),('redis://:local-secret@redis.newapi-master.svc:6379/2','')))
        env['local_redis_settings']=lambda *_:next(results)
        session.edit_redis()
        self.assertEqual(session.values['redis_mode'],'existing')
        self.assertEqual(session.values['redis_image'],'')
        self.assertEqual(urlsplit(session.values['redis_url']).hostname,'redis.newapi-master.svc')
        self.assertIn('只读校验失败',picked[1])

    def test_local_redis_manual_credentials_and_failed_probe(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        fn=helpers['local_redis_settings']; env=fn.__globals__
        a=Namespace(context='fixture',namespace='newapi-master')
        env['redis_workload_container']=lambda *_:{'name':'redis'}
        env['local_redis_credentials']=lambda *_:self.fail('manual choice must not read Secret')
        env['choose']=lambda title,options,default=0: 'redis' if title.startswith('选择本命名空间') else 'manual'
        env['ask']=lambda prompt,default='',secret=False:'fixture-manual' if secret else ''
        def probe(ctx,ns,service,url,**kwargs):
            self.assertEqual(url.password,'fixture-manual')
            self.assertEqual(kwargs,{'container':'redis','explain':True})
            raise env['ConfigError']('Redis 只读探测失败')
        env['redis_inventory']=probe
        self.assertEqual(fn(a,[('redis',6379)],'redis://:other@cloud.example/0'),(None,'Redis 只读探测失败'))

    def test_local_redis_literal_requirepass_and_conflicting_credentials(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        fn=helpers['local_redis_credentials']
        a=Namespace(context='fixture',namespace='newapi-master')
        container={'name':'redis','command':['redis-server'],'args':['--requirepass','literal-password']}
        self.assertEqual(fn(a,container),('','literal-password'))
        container['env']=[{'name':'REDIS_PASSWORD','value':'different-password'}]
        self.assertIsNone(fn(a,container))
        self.assertIsNone(fn(a,{'command':['sh','-c'],'args':['redis-server --requirepass literal-password']}))

    def test_setup_returns_to_safe_default_and_keeps_menu_open(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        menu=helpers['interactive']; env=menu.__globals__
        with tempfile.TemporaryDirectory() as directory:
            path=Path(directory); actions=[]; frames=[]
            replies=iter(('1','2',None,'3','0'))
            def choose(title,options,default=0,header=''):
                frames.append((options[default][0],header))
                return next(replies)
            def action(argv):
                actions.append(argv)
                if argv[0]=='setup': (path/'profile.json').touch()
            env['choose']=choose
            env['choose_menu_target']=lambda:('fixture','newapi-master',path)
            env['restore_menu_target']=lambda:None
            env['remember_menu_target']=lambda *args:None
            env['show_menu_status']=lambda target: print('保留目标' if target else '未选择')
            env['main']=action
            menu()
        self.assertEqual([argv[0] for argv in actions],['setup','install'])
        self.assertNotIn('--apply',actions[1])
        self.assertEqual([default for default,_ in frames],['1','2','3','3','3'])
        self.assertIn('设置已保存，已返回主菜单',frames[2][1])
        self.assertIn('保留目标',frames[3][1])

    def test_image_tag_uses_only_matching_secret_and_cleans_temporary_credentials(self):
        from unittest.mock import patch
        helpers=runpy.run_path(str(BASE/'install.py'))
        resolve=helpers['resolve_image']; env=resolve.__globals__
        cfg={'auths':{'https://registry.local/v1/':{'auth':'fixture-auth'},'another.local':{'auth':'other-auth'}},'credsStore':'wrong-helper'}
        secret={'type':'kubernetes.io/dockerconfigjson','data':{'.dockerconfigjson':base64.b64encode(json.dumps(cfg).encode()).decode()}}
        lookups=[]
        def lookup(ctx,ns,kind,name):
            lookups.append((ctx,ns,kind,name)); return secret
        env['get']=lookup
        paths=[]
        def inspect(argv,**kwargs):
            path=Path(argv[2])/'config.json'; paths.append(path)
            self.assertEqual(stat.S_IMODE(path.stat().st_mode),0o600)
            self.assertEqual(json.loads(path.read_bytes()),{'auths':{'registry.local':{'auth':'fixture-auth'}}})
            self.assertIn('inspect',argv)
            self.assertNotIn('fixture-auth',' '.join(argv))
            return subprocess.CompletedProcess(argv,0,'sha256:'+'a'*64+'\n','')
        with patch.object(subprocess,'run',side_effect=inspect):
            value=resolve('registry.local/team/analytics-site:v0.1.0','mirror','newapi-master','registry-secret')
        self.assertEqual(value,'registry.local/team/analytics-site:v0.1.0@sha256:'+'a'*64)
        self.assertEqual(lookups,[('mirror','newapi-master','secret','registry-secret')])
        self.assertFalse(paths[0].exists())
        with self.assertRaises(helpers['ConfigError']):
            resolve('unknown.local/team/analytics-site:v0.1.0','mirror','newapi-master','registry-secret')

    def test_direct_version_image_needs_no_docker_or_registry_secret_read(self):
        from unittest.mock import patch
        helpers=runpy.run_path(str(BASE/'install.py'))
        step=helpers['SetupSession'].edit_image if 'SetupSession' in helpers else None
        if step is None:
            step=next(c.edit_image for c in helpers.values() if isinstance(c,type) and 'edit_image' in c.__dict__)
        env=step.__globals__
        image='registry.local:5000/team/analytics-site:v0.1.9'
        def no_registry(*args,**kwargs):
            self.fail('direct tag mode must not inspect registry or read its Secret')
        env['resolve_image']=no_registry
        env['registry_auth']=no_registry
        env['pull_secret_suggestion']=lambda *args:''
        values={}
        session=Namespace(a=Namespace(context='fixture',namespace='newapi-master',wizard=True),values=values,previous=None)
        replies=iter((image,'pull-secret'))
        env['ask']=lambda *args,**kwargs:next(replies)
        env['choose']=lambda title,options,*args,**kwargs:options[0][0]
        with patch.object(subprocess,'run',side_effect=no_registry), contextlib.redirect_stdout(io.StringIO()):
            step(session)
        self.assertEqual(values,{'image':image,'pull':'pull-secret'})
        replies=iter((image,'pull-secret'))
        with patch.object(subprocess,'run',side_effect=no_registry), contextlib.redirect_stdout(io.StringIO()):
            step(session)
        self.assertEqual(values['image'],image)
        self.assertEqual(helpers['analytics_image'](image),image)
        for bad in ('registry.local/team/image','registry.local/team/image:latest','registry.example.invalid/image:v1','registry.local/team/image:v1 bad'):
            with self.assertRaises(helpers['ConfigError']):
                helpers['analytics_image'](bad)
        yaml=helpers['app_templates']('fixture','app','fixture-node','/data/analytics-site',image,'pull-secret','owner','a'*64)
        self.assertIn('image: "'+image+'"',yaml)
        self.assertIn('imagePullPolicy: Always',yaml)

    def test_legacy_image_pin_keeps_working_without_inventing_a_version(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        image='registry.local:5000/team/analytics-site@sha256:'+'a'*64
        self.assertEqual(helpers['resolve_image'](image,'fixture','newapi-master','unused-secret'),image)
        self.assertEqual(helpers['image_version'](image),'未记录版本号（sha256:aaaaaaaaaaaa…）')

    def test_oss_restore_offer_only_saves_selection_after_confirmed_listing(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        offer=helpers['offer_oss_restore']; env=offer.__globals__
        snapshot='mirror-'+'1'*19
        key=f'analytics-site/snapshots/{snapshot}/analytics-site-{snapshot}-backup-'+('2'*19)+'.objects.json'
        values={'backup':'oss','endpoint':'https://oss.example.test','bucket':'fixture',
                'region':'fixture','prefix':'analytics-site','ak':'synthetic-ak','sk':'synthetic-sk'}
        listed=[]
        def list_backups(settings):
            listed.append(settings['prefix'])
            return [(key,snapshot,'objects')],False
        env['list_existing_oss_backups']=list_backups
        with tempfile.TemporaryDirectory() as directory:
            path=Path(directory); plan=path/'oss-restore-plan.json'
            env['choose']=lambda *args,**kw:'no'
            self.assertIn('已取消',offer(path,values))
            self.assertEqual(listed,[])
            self.assertFalse(plan.exists())
            replies=iter(('yes',key))
            env['choose']=lambda *args,**kw:next(replies)
            self.assertIn('尚未下载',offer(path,values))
            self.assertEqual(json.loads(plan.read_bytes()),{'bucket':'fixture','key':key})
            self.assertEqual(stat.S_IMODE(plan.stat().st_mode),0o600)

    def test_oss_endpoint_accepts_bare_domain_and_infers_region(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        normalize=helpers['normalize_oss_endpoint']
        target=('https://s3.oss-cn-beijing-internal.aliyuncs.com','cn-beijing')
        self.assertEqual(normalize('oss-cn-beijing-internal.aliyuncs.com'),target)
        self.assertEqual(normalize(target[0]+'/'),target)
        self.assertEqual(normalize('oss-cn-beijing.aliyuncs.com'),('https://s3.oss-cn-beijing.aliyuncs.com','cn-beijing'))
        self.assertEqual(normalize('s3.example.invalid:443'),('https://s3.example.invalid:443',''))
        for invalid in ('http://oss-cn-beijing.aliyuncs.com', 'https://bucket.oss-cn-beijing.aliyuncs.com', 'https://oss-cn-beijing.aliyuncs.com/path', 'https://oss-cn-beijing.aliyuncs.com:443', 'https://user:secret@oss-cn-beijing.aliyuncs.com', 'https://oss-cn-beijing.aliyuncs.com?'):
            with self.assertRaises(helpers['ConfigError']): normalize(invalid)

    def test_wizard_recovers_completed_steps_after_error_and_reopen(self):
        with tempfile.TemporaryDirectory() as temp:
            root=Path(temp); output=root/'private'; log=root/'log'
            fixture=root/'kubectl'; fixture.write_text(FIXTURE); fixture.chmod(0o700)
            env={**os.environ,'HOME':str(root),'PATH':str(root)+':'+os.environ['PATH'],'KUBECTL_TEST_LOG':str(log)}
            args=[sys.executable,'-I',str(BASE/'install.py'),'setup','--wizard','--context','fixture-context','--output',str(output)]
            initial=['identity','','','fixture','示例环境','node','','image','no-tag','', 'back']
            first=subprocess.run(args,input='\n'.join(initial)+'\n',env=env,text=True,capture_output=True,check=False)
            self.assertEqual(first.returncode,0,first.stderr)
            self.assertIn('此前已保存的项目不变',first.stdout)
            stage=output/'draft.json'; saved=json.loads(stage.read_text())
            self.assertEqual(saved['completed'],['identity','node'])
            self.assertEqual(stat.S_IMODE(stage.stat().st_mode),0o600)
            self.assertFalse((output/'settings.yaml').exists())
            image='registry.svc/analytics:v0.1.3@sha256:'+'a'*64
            second=subprocess.run(args,input=f'image\n{image}\n\ngenerate\nback\n',env=env,text=True,capture_output=True,check=False)
            self.assertEqual(second.returncode,0,second.stderr)
            self.assertIn('[已保存] 环境 ID 和显示名称',second.stdout)
            self.assertIn('请先完成：PostgreSQL',second.stdout)
            saved=json.loads(stage.read_text())
            self.assertEqual(saved['completed'],['identity','image','node'])
            self.assertEqual(saved['values']['display'],'示例环境')
            self.assertEqual(saved['values']['image'],image)
            reopened=subprocess.run(args,input='image\n\n\nback\n',env=env,text=True,capture_output=True,check=False)
            self.assertEqual(reopened.returncode,0,reopened.stderr)
            self.assertIn('[registry.svc/analytics:v0.1.3]',reopened.stdout)
            self.assertNotIn('@sha256:',reopened.stdout)
            self.assertEqual(json.loads(stage.read_text())['values']['image'],image)
            self.assertFalse((output/'settings.yaml').exists())
            self.assertFalse(any(json.loads(line)[0]=='apply' for line in log.read_text().splitlines()))

    def test_service_switches_require_confirmation_and_production_https(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        setup=helpers['SetupSession']
        session=setup.__new__(setup); session.completed={'identity'}
        session.values={'environment':'production'};session.previous=None
        session.a=Namespace(context='fixture',namespace='newapi-master',wizard=True)
        env=setup.edit_customer_api.__globals__
        choices=[]; inputs=iter(('https://new-api.example.test','2025-01-01'))
        def choose(title,options,default=0):
            choices.append((title,options[default][0]))
            return 'yes'
        env['choose']=choose; env['ask']=lambda *a,**kw:next(inputs)
        env['new_api_service_origin']=lambda *_:''
        session.edit_customer_api()
        self.assertEqual(choices[0][1],'yes','新配置默认选择开启 API')
        self.assertTrue(session.values['customer_api'])
        self.assertEqual(session.values['customer_api_start'],'2025-01-01')
        with self.assertRaises(helpers['ConfigError']):
            helpers['validate_customer_api']('http://new-api.example.test','2025-01-01','production')

    def test_pg_maintenance_defaults_to_on_but_preserves_saved_off(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        setup=helpers['SetupSession']; env=setup.edit_pg_maintenance.__globals__
        session=setup.__new__(setup); session.completed={'identity'}
        for environment in ('production','mirror'):
            with self.subTest(environment=environment):
                session.values={'environment':environment}
                choices=[]
                replies=iter(('yes','no','yes','yes','no','no'))
                def choose(title,options,default=0):
                    choices.append((title,options[default][0]))
                    return next(replies)
                env['choose']=choose
                with self.assertRaises(helpers['ConfigError']):
                    session.edit_pg_maintenance()
                self.assertNotIn('pg_maintenance',session.values)
                self.assertEqual(choices[0][1],'yes')
                self.assertEqual(choices[1][1],'no')
                self.assertEqual('HTTPS' in choices[1][0],environment=='production')
                session.edit_pg_maintenance()
                self.assertTrue(session.values['pg_maintenance'])
                session.edit_pg_maintenance()
                self.assertFalse(session.values['pg_maintenance'])
                session.edit_pg_maintenance()
                self.assertEqual(choices[-1][1],'no')
                self.assertFalse(session.values['pg_maintenance'])

    def test_restores_unique_existing_config_and_custom_last_target_offline(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        restore=helpers['restore_menu_target']; env=restore.__globals__
        with tempfile.TemporaryDirectory() as directory:
            root=Path(directory); home=root/'local'; home.mkdir(mode=0o700)
            env['menu_home']=lambda:home
            for path in (home/'older',root/'custom'):
                path.mkdir(mode=0o700)
                data={'context':'fixture','namespace':'newapi-master'}
                helpers['private_write'](path/'draft.json',json.dumps(data).encode())
            self.assertEqual(restore(),('fixture','newapi-master',home/'older'))
            helpers['remember_menu_target'](('fixture','newapi-master',root/'custom'))
            self.assertEqual(restore(),('fixture','newapi-master',root/'custom'))
            self.assertEqual(stat.S_IMODE((home/'last-target.json').stat().st_mode),0o600)

    def test_pg_password_lookup_checks_target_and_never_prints_secret(self):
        from types import SimpleNamespace
        helpers=runpy.run_path(str(BASE/'install.py'))
        lookup=helpers['show_pg_root_password']; env=lookup.__globals__
        shown=[]
        env['use_terminal_ui']=lambda:True
        env['terminal_ui']=lambda:SimpleNamespace(select=lambda *args,**kw:shown.append(kw['header']))
        env['choose']=lambda *args,**kw:'yes'
        env['namespace_uid']=lambda *args:'fixture-uid'
        env['discover']=lambda *args:({'postgres':{}},{})
        def get_creds(*args):
            self.assertEqual(args[-1],('SQL_DSN','LOG_SQL_DSN'))
            return {'SQL_DSN':'postgresql://root:synthetic-root-only@postgres:5432/new-api'}
        env['discovered_connections']=get_creds
        with tempfile.TemporaryDirectory() as directory:
            path=Path(directory)
            data={'context':'fixture','namespace':'newapi-master','namespace_uid':'fixture-uid','values':{'dsn':'postgresql://readonly:synthetic@postgres.newapi-master.svc:5432/new-api'}}
            helpers['private_write'](path/'draft.json',json.dumps(data).encode())
            out=io.StringIO()
            with contextlib.redirect_stdout(out):
                self.assertTrue(lookup(('fixture','newapi-master',path)))
            self.assertNotIn('synthetic-root-only',out.getvalue())
            self.assertIn('synthetic-root-only',shown[0])
            self.assertNotIn('synthetic-root-only',(path/'draft.json').read_text())
            with self.assertRaises(helpers['ConfigError']):
                lookup(('wrong-context','newapi-master',path))

    def test_admin_password_reveal_requires_confirmation_and_uses_generated_profile(self):
        from types import SimpleNamespace
        helpers=runpy.run_path(str(BASE/'install.py'))
        reveal=helpers['show_admin_password']; env=reveal.__globals__
        shown=[]
        env['use_terminal_ui']=lambda:True
        env['terminal_ui']=lambda:SimpleNamespace(select=lambda *args,**kw:shown.append(kw['header']))
        with tempfile.TemporaryDirectory() as directory:
            path=Path(directory)
            target=('fixture','newapi-master',path)
            metadata={'context':target[0],'namespace':target[1]}
            draft={**metadata,'values':{'admin':'synthetic-draft-password'}}
            helpers['private_write'](path/'draft.json',json.dumps(draft).encode())
            values=json.dumps({'admin':'synthetic-generated-password'}).encode()
            helpers['private_write'](path/'values.json',values)
            profile={**metadata,'values_sha256':hashlib.sha256(values).hexdigest()}
            helpers['private_write'](path/'profile.json',json.dumps(profile).encode())
            env['choose']=lambda *args,**kw:'no'
            self.assertFalse(reveal(target))
            self.assertEqual(shown,[])
            env['choose']=lambda *args,**kw:'yes'
            out=io.StringIO()
            with contextlib.redirect_stdout(out):
                self.assertTrue(reveal(target))
            self.assertIn('synthetic-generated-password',shown[0])
            self.assertNotIn('synthetic-draft-password',shown[0])
            self.assertNotIn('synthetic-generated-password',out.getvalue())
            with self.assertRaises(helpers['ConfigError']):
                reveal(('wrong-context','newapi-master',path))
            env['use_terminal_ui']=lambda:False
            with self.assertRaises(helpers['ConfigError']):
                reveal(target)
            self.assertEqual(len(shown),1)

    def test_internal_auth_origin_discovery_and_production_http_scope(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        discover=helpers['new_api_service_origin']; env=discover.__globals__
        service={'spec':{'selector':{'app':'new-api'},'ports':[{'port':3000}]}}
        deploy={'spec':{'template':{'metadata':{'labels':{'app':'new-api'}}}}}
        env['get']=lambda context,namespace,kind,name,**kw:service if kind=='service' else deploy
        origin=discover('fixture','newapi-master')
        self.assertEqual(origin,'http://new-api.newapi-master.svc:3000')
        self.assertEqual(helpers['validate_customer_api'](origin,'2025-01-01','production',origin)[0],origin)
        with self.assertRaises(helpers['ConfigError']):
            helpers['validate_customer_api']('http://other.newapi-master.svc:3000','2025-01-01','production',origin)
        service['spec']['selector']['app']='other'
        self.assertEqual(discover('fixture','newapi-master'),'')

    def test_production_pg_tls_exception_matches_service_dns_and_tcp_port(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        verify=helpers['validate_dsn']; error=helpers['ConfigError']
        services={'postgres':{'spec':{'type':'NodePort','selector':{'app':'postgres'},'ports':[{'port':5432,'nodePort':30432}]}}}
        prefix='postgresql://readonly:fixture@'
        for endpoint in ('postgres.newapi-master.svc:5432','postgres.newapi-master.svc.cluster.local:5432'):
            dsn=prefix+endpoint+'/db?sslmode=disable'
            self.assertEqual(verify(dsn,'production','fixture','newapi-master',services),dsn)
        for endpoint in ('postgres.other.svc:5432','postgres.newapi-master.svc.evil.invalid:5432',
                         'postgres.newapi-master.svc:30432','pg.example.test:5432'):
            with self.assertRaises(error):
                verify(prefix+endpoint+'/db?sslmode=disable','production','fixture','newapi-master',services)
        dsn=prefix+'pg.example.test:5432/db?sslmode=verify-full'
        self.assertEqual(verify(dsn,'production','fixture','newapi-master',services),dsn)

    def test_http_debug_requires_confirmation_and_preserves_pg_write_setting(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        setup=helpers['SetupSession']; env=setup.edit_http_debug.__globals__
        session=setup.__new__(setup); session.completed={'identity'}
        session.values={'environment':'production','pg_maintenance':True}
        selections=iter(('http','no','http','yes','no','yes','yes','https'))
        def choose(title, options, default=0):
            selection=next(selections)
            self.assertIn(selection,[key for key,_ in options])
            return selection
        env['choose']=choose
        with self.assertRaises(helpers['ConfigError']): session.edit_http_debug()
        self.assertTrue(session.values['pg_maintenance'])
        self.assertNotIn('http_debug',session.values)
        session.edit_http_debug()
        self.assertTrue(session.values['http_debug'])
        self.assertTrue(session.values['pg_maintenance'])
        session.edit_pg_maintenance()
        self.assertFalse(session.values['pg_maintenance'])
        self.assertTrue(session.values['http_debug'])
        session.edit_pg_maintenance()
        self.assertTrue(session.values['pg_maintenance'])
        self.assertTrue(session.values['http_debug'])
        session.edit_http_debug()
        self.assertFalse(session.values['http_debug'])
        self.assertTrue(session.values['pg_maintenance'])

    def test_shared_pg_root_requires_confirmation_and_uses_bound_service(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        fn=helpers['pg_settings']; env=fn.__globals__
        services={'postgres':{'spec':{'type':'NodePort','selector':{'app':'postgres'},'ports':[{'port':5432}]}}}
        discovered=urlsplit('postgresql://root:synthetic-only@postgres:5432/new-api')
        args=Namespace(wizard=True,pg_secret=None)
        env['choose']=lambda *a,**kw:next(selections)
        env['ask']=lambda label,default='',**kw: 'ROOT' if label.endswith('输入 ROOT') and confirmed else default
        stdout=io.StringIO()
        selections=iter(('service','postgres','root')); confirmed=False
        with contextlib.redirect_stdout(stdout), self.assertRaises(helpers['ConfigError']):
            fn(args,'fixture','newapi-master','production','',services,discovered)
        selections=iter(('service','postgres','root')); confirmed=True
        with contextlib.redirect_stdout(stdout):
            result=urlsplit(fn(args,'fixture','newapi-master','production','',services,discovered))
        self.assertEqual((result.hostname,result.port,result.username,result.password,result.query),
                         ('postgres.newapi-master.svc',5432,'root','synthetic-only','sslmode=disable'))
        self.assertNotIn('synthetic-only',stdout.getvalue())

    def test_reject_untrusted_pg_settings(self):
        helpers=runpy.run_path(str(BASE/'install.py'))
        verify=helpers['validate_dsn']; error=helpers['ConfigError']
        for dsn in ('postgresql://root:fixture@postgres/db?sslmode=verify-full',
                    'postgresql://readonly:fixture@postgres/db?sslmode=disable',
                    'postgresql://readonly:fixture@postgres/db?sslmode=verify-full&user=root',
                    'postgresql://readonly:fixture@host-a,host-b/db?sslmode=verify-full'):
            with self.assertRaises(error): verify(dsn,'production')


if __name__=='__main__':
    unittest.main()
