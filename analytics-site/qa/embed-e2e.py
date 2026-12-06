#!/usr/bin/env python3
"""Only for the ephemeral mirror fixture. HTTP loopback models the TLS proxy hop."""
import json
import os
import time
import urllib.error
import urllib.parse
import urllib.request

BASE=os.environ.get('ANALYTICS_EMBED_E2E_BASE','http://127.0.0.1:3005')
API='/api/analytics/v1'
PARENT='https://ops.example.test'
SK='a1111111111111111111111111111111'

def call(path,method='GET',body=None,headers=None,expected=200):
    h={'X-Analytics-Action':'1'}
    h.update(headers or {})
    if body is not None:
        h['Content-Type']='application/json'
        body=json.dumps(body).encode()
    req=urllib.request.Request(BASE+path,method=method,data=body,headers=h)
    try:
        response=urllib.request.urlopen(req,timeout=12)
    except urllib.error.HTTPError as exc:
        response=exc
    with response:
        content=response.read()
        assert response.status==expected, (path,response.status,expected,content[:300])
        try:
            content=json.loads(content)
        except (ValueError,UnicodeError):
            pass
        return content,response.headers

def issue(uid,sk,expected=200,page='overview',parent=PARENT):
    return call(API+'/embed/ticket','POST',{'page':page,'parent_origin':parent},
                {'Authorization':'Bearer '+sk,'New-Api-User':str(uid)},expected)[0]

for i in range(60):
    try:
        call('/readyz')
        break
    except (OSError,AssertionError):
        time.sleep(1)
else:
    raise RuntimeError('embed fixture failed to become ready')

call(API+'/embed/ticket','POST',{'page':'overview','parent_origin':PARENT},expected=401)
for uid,sk in [(101,'x'*32),(102,SK),(102,'b2222222222222222222222222222222'),
               (103,'c3333333333333333333333333333333'),(104,'d4444444444444444444444444444444')]:
    issue(uid,sk,expected=403)
issue(101,SK,expected=400,parent='https://bad.example/path')
issue(101,SK,expected=400,parent='http://public.example.test')
issue(101,SK,expected=400,parent='http://192.168.1.5:3002')
issue(101,SK,expected=400,page='settings')
grant=issue(101,SK)
frame,ticket=grant['frame'],grant['ticket']
assert SK not in json.dumps(grant)
def html(frame,page='overview'):
    return call('/?'+urllib.parse.urlencode({'embed':'1','page':page,'frame':frame}))[1]
assert "frame-ancestors "+PARENT in html(frame)['Content-Security-Policy']
assert "frame-ancestors 'none'" in html(frame+'tampered')['Content-Security-Policy']
assert "frame-ancestors 'none'" in html(frame,'logs')['Content-Security-Policy']
assert "frame-ancestors 'none'" in call('/')[1]['Content-Security-Policy']
body={'skey':ticket,'frame':frame,'page':'overview'}
call(API+'/embed/session','POST',{**body,'page':'logs'},expected=401)
other=issue(101,SK)
call(API+'/embed/session','POST',{**body,'frame':other['frame']},expected=401)
session=call(API+'/embed/session','POST',body)[0]['session']
call(API+'/embed/session','POST',body,expected=401)
headers={'X-Analytics-Embed':'1','X-Analytics-Embed-Frame':frame,'X-Analytics-Embed-Session':session}
assert call(API+'/me',headers=headers)[0]['role']=='embed-readonly'
call(API+'/me',expected=401)
call(API+'/me',headers={**headers,'X-Analytics-Embed-Frame':other['frame']},expected=401)
call(API+'/admin/config',headers=headers,expected=403)
call(API+'/admin/sync','POST',{},headers,403)
print('PASS: source administrator SK/UID, revoked/ordinary users, frame scope, single use, read-only session')

# Exact localhost parent must work with either standalone cookie mode.
for local_parent in ('http://localhost:3002','http://127.0.0.1:3002','http://[::1]:3002'):
    grant=issue(101,SK,parent=local_parent)
    assert 'frame-ancestors '+local_parent+';' in html(grant['frame'])['Content-Security-Policy']
    local_session=call(API+'/embed/session','POST',{'skey':grant['ticket'],'frame':grant['frame'],'page':'overview'})[0]['session']
    local_headers={'X-Analytics-Embed':'1','X-Analytics-Embed-Frame':grant['frame'],'X-Analytics-Embed-Session':local_session}
    assert call(API+'/me',headers=local_headers)[0]['role']=='embed-readonly'
    call(API+'/admin/config',headers=local_headers,expected=403)
print('PASS: localhost HTTP parents, exact CSP and unchanged authorization fences')

bills_grant=issue(101,SK,page='bills')
assert "frame-ancestors "+PARENT in html(bills_grant['frame'],'bills')['Content-Security-Policy']
bills_session=call(API+'/embed/session','POST',{'skey':bills_grant['ticket'],'frame':bills_grant['frame'],'page':'bills'})[0]['session']
bills_headers={'X-Analytics-Embed':'1','X-Analytics-Embed-Frame':bills_grant['frame'],'X-Analytics-Embed-Session':bills_session}
assert isinstance(call(API+'/bills',headers=bills_headers)[0],list)
call(API+'/bills','POST',{'snapshot_id':'latest','start_date':'2026-12-01','end_date':'2026-12-01','user_id':1,'confirm':True,'preview_confirmed':True},bills_headers,403)
call(API+'/bills/missing/cancel','POST',{},bills_headers,403)
call(API+'/bills/missing/void','POST',{},bills_headers,403)
call(API+'/bills/missing','DELETE',None,bills_headers,403)
print('PASS: bills page embed ticket, read-only bill list and blocked bill mutations')

# The destructive page is deliberately restricted to source role 100 and
# a page-bound grant. Exercise only auth and validation, never DELETE.
ROOT_SK='e5555555555555555555555555555555'
assert issue(101,SK,expected=403,page='error-governance')['error']=='EMBED_ROOT_REQUIRED'
issue(103,'c3333333333333333333333333333333',expected=403,page='error-governance')
issue(104,'d4444444444444444444444444444444',expected=403,page='error-governance')
root_grant=issue(105,ROOT_SK,page='error-governance')
assert ROOT_SK not in json.dumps(root_grant)
assert "frame-ancestors "+PARENT in html(root_grant['frame'],'error-governance')['Content-Security-Policy']
root_body={'skey':root_grant['ticket'],'frame':root_grant['frame'],'page':'error-governance'}
call(API+'/embed/session','POST',{**root_body,'page':'logs'},expected=401)
root_session=call(API+'/embed/session','POST',root_body)[0]
assert root_session['role']=='embed-error-governance'
root_headers={'X-Analytics-Embed':'1','X-Analytics-Embed-Frame':root_grant['frame'],'X-Analytics-Embed-Session':root_session['session']}
assert call(API+'/me',headers=root_headers)[0]['role']=='embed-error-governance'
governance=call(API+'/admin/error-governance',headers=root_headers)[0]
assert 'available' in governance
call(API+'/admin/config',headers=root_headers,expected=403)
call(API+'/admin/sync','POST',{},root_headers,403)
call(API+'/bills',headers=root_headers,expected=403)
call(API+'/queries','POST',{},root_headers,403)
call(API+'/admin/error-governance',headers=headers,expected=403)
call(API+'/admin/error-governance/start','POST',{},bills_headers,403)
if governance['available']:
    call(API+'/admin/error-governance/clusters','POST',{},root_headers,400)
    call(API+'/admin/error-governance/preview','POST',{},root_headers,400)
    call(API+'/admin/error-governance/start','POST',{},root_headers,400 if governance['write_enabled'] else 409)
print('PASS: root-only error governance session, exact route isolation and safe validation')

# Monitoring overview is a separate root-only, non-destructive scope.
assert issue(101,SK,expected=403,page='error-overview')['error']=='EMBED_ROOT_REQUIRED'
overview_grant=issue(105,ROOT_SK,page='error-overview')
assert "frame-ancestors "+PARENT in html(overview_grant['frame'],'error-overview')['Content-Security-Policy']
assert "frame-ancestors 'none'" in html(overview_grant['frame'],'error-governance')['Content-Security-Policy']
overview_body={'skey':overview_grant['ticket'],'frame':overview_grant['frame'],'page':'error-overview'}
call(API+'/embed/session','POST',{**overview_body,'page':'error-governance'},expected=401)
overview_session=call(API+'/embed/session','POST',overview_body)[0]
assert overview_session['role']=='embed-error-overview'
overview_headers={'X-Analytics-Embed':'1','X-Analytics-Embed-Frame':overview_grant['frame'],'X-Analytics-Embed-Session':overview_session['session']}
assert call(API+'/me',headers=overview_headers)[0]['role']=='embed-error-overview'
assert 'available' in call(API+'/admin/error-governance/overview',headers=overview_headers)[0]
for suffix in ('','/audit','/alerts'):
    call(API+'/admin/error-governance'+suffix,headers=overview_headers,expected=403)
for suffix in ('/start','/preview','/control','/clusters','/rules','/alerts/rules','/overview/cancel'):
    call(API+'/admin/error-governance'+suffix,'POST',{},overview_headers,403)
call(API+'/admin/config',headers=overview_headers,expected=403)
call(API+'/admin/error-governance/overview',headers=headers,expected=403)
print('PASS: mobile overview grant cannot access governance actions')
