-- Only for the ephemeral CI PostgreSQL container. Never execute on New API.
CREATE TABLE public.channels (id bigint PRIMARY KEY, name text NOT NULL);
CREATE TABLE public.users (id bigint PRIMARY KEY, username text NOT NULL, access_token char(32), role integer NOT NULL DEFAULT 1, status integer NOT NULL DEFAULT 1, deleted_at timestamptz);
CREATE TABLE public.logs (
 id bigint PRIMARY KEY, created_at bigint NOT NULL, user_id bigint NOT NULL,
 username text, token_id bigint, token_name text, "group" text, model_name text,
 channel_id bigint, type integer NOT NULL, quota bigint, prompt_tokens bigint,
 completion_tokens bigint, use_time double precision, frt_ms double precision,
 is_stream boolean, stream_error boolean, ip text, request_id text,
 upstream_request_id text, site text, source_id bigint, other text, content text
);
CREATE TABLE public.login_logs (
 id bigint PRIMARY KEY, created_at bigint NOT NULL, user_id bigint NOT NULL,
 username text, login_method text, ip text, other text, content text
);
CREATE TABLE public.midjourneys (
 id bigint PRIMARY KEY, submit_time bigint NOT NULL, user_id bigint,
 channel_id bigint, mj_id text, action text, status text, quota bigint,
 code integer, progress text, start_time bigint, finish_time bigint,
 state text, image_url text, video_url text, prompt text, description text, fail_reason text
);
CREATE TABLE public.tasks (
 id bigint PRIMARY KEY, submit_time bigint NOT NULL, created_at bigint NOT NULL,
 updated_at bigint NOT NULL, user_id bigint, channel_id bigint, task_id text,
 platform text, action text, status text, quota bigint, "group" text,
 progress text, start_time bigint, finish_time bigint, fail_reason text,
 properties jsonb, private_data jsonb
);
INSERT INTO channels VALUES (1,'Fixture A'),(2,'Fixture B');
INSERT INTO users(id,username) VALUES(1,'alice'),(2,'bob');
INSERT INTO users(id,username,access_token,role,status,deleted_at) VALUES
 (101,'fixture-admin','a1111111111111111111111111111111',10,1,NULL),
 (102,'fixture-user','b2222222222222222222222222222222',1,1,NULL),
 (103,'fixture-disabled','c3333333333333333333333333333333',100,2,NULL),
 (104,'fixture-deleted','d4444444444444444444444444444444',100,1,now()),
 (105,'fixture-root','e5555555555555555555555555555555',100,1,NULL);
INSERT INTO logs VALUES
 (1,extract(epoch from now())::bigint-70,1,'alice',10,'demo-token','default','demo-model',1,5,0,5,0,1,NULL,true,NULL,'192.0.2.1','retry','up-1','',0,'{"status_code":429,"error_type":"rate_limit","error_code":"too_many_requests","stage":"relay","admin_info":{"user_agent":"fixture-rejection/1.0","token_fingerprint":"never-export-this-secret"}}','fixture'),
 (2,extract(epoch from now())::bigint-60,1,'alice',10,'demo-token','default','demo-model',2,2,10,100,25,2,300,true,false,'192.0.2.1','retry','up-2','',0,'{"cache_tokens":20,"group_ratio":2,"model_ratio":2,"model_price":-1,"completion_ratio":4,"cache_ratio":0.1,"client_info":{"user_agent":"claude-cli/2.1.266 (external, cli)","client_name":"claude-cli","client_version":"2.1.266","sdk_version":"0.112.1","client_headers":{"Session_id":"never-export-this-secret"}},"request_conversion":["OpenAI Compatible","Claude Messages"],"admin_info":{"use_channel":["1","2"],"usage_backfill":{"status":"warning","reason":"upstream_stream_abnormal","attempts":2,"upstream_stream_status":"error","upstream_stream_end_reason":"scanner_error","private":"never-export-this-secret"}}}','fixture'),
 (3,extract(epoch from now())::bigint-50,2,'bob',11,'demo-token-2','default','demo-model',2,2,5,20,2,3,400,true,false,'192.0.2.2','','up-3','',0,'{}','fixture'),
 (4,extract(epoch from now())::bigint-40,1,'alice',0,'','','',0,1,0,0,0,NULL,NULL,false,NULL,'192.0.2.1','','','',0,'{}','fixture');
INSERT INTO login_logs VALUES(1,extract(epoch from now())::bigint-60,1,'alice','password','192.0.2.1','{"user_agent":"Mozilla/5.0 FixtureBrowser/1.0"}','fixture');
INSERT INTO midjourneys VALUES(1,(extract(epoch from now())::bigint-60)*1000,1,1,'mj-fixture','generate','SUCCESS',3,0,'100%',0,0,'done','','','fixture prompt','','');
INSERT INTO tasks VALUES(1,extract(epoch from now())::bigint-60,extract(epoch from now())::bigint-60,extract(epoch from now())::bigint-60,1,1,'task-fixture','fixture','generate','SUCCESS',3,'default','100%',0,0,'','{"origin_model_name":"fixture"}','{"key":"never-export-this-secret"}');
ALTER TABLE logs ADD COLUMN usage_backfill_status varchar(16) DEFAULT '';
UPDATE logs SET usage_backfill_status='warning' WHERE id=2;
-- Native chart aggregates are deliberately different from the mirror log counts.
CREATE TABLE public.quota_data (
 id bigint PRIMARY KEY, model_name varchar(64), created_at bigint NOT NULL,
 count bigint NOT NULL, user_id bigint
);
INSERT INTO public.quota_data VALUES
 (1,'traffic-a',(extract(epoch from now())::bigint/3600-2)*3600,12,1),
 (2,'traffic-a',(extract(epoch from now())::bigint/3600-2)*3600,5,2),
 (3,'traffic-b',(extract(epoch from now())::bigint/3600-2)*3600,3,1),
 (4,'traffic-a',(extract(epoch from now())::bigint/3600)*3600,8,1),
 (5,'outside-window',(extract(epoch from now())::bigint/3600-50)*3600,999,1);
CREATE ROLE analytics_reader LOGIN PASSWORD 'ci-reader-password-only';
GRANT USAGE ON SCHEMA public TO analytics_reader;
GRANT SELECT ON public.logs,public.login_logs,public.midjourneys,public.tasks,public.channels,public.users TO analytics_reader;
GRANT SELECT (model_name, created_at, count) ON public.quota_data TO analytics_reader;
ALTER ROLE analytics_reader SET default_transaction_read_only = on;
