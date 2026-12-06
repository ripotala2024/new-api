-- Only run as the FINAL test of the disposable analytics_mirror CI database.
-- Model the upgraded New API schema and authority receipts, not a substitute
-- for the real New API/OPS/Analytics end-to-end test.
ALTER TABLE public.users ADD COLUMN auth_version bigint NOT NULL DEFAULT 1;
CREATE TABLE public.options ("key" text PRIMARY KEY, value text NOT NULL);
INSERT INTO public.options VALUES ('LegacyAccessTokenRetireAt',(extract(epoch from now())::bigint-3600)::text);
CREATE TABLE public.user_access_tokens (
 id bigint PRIMARY KEY, user_id bigint NOT NULL, token_hash varchar(64) NOT NULL,
 scopes varchar(2048) NOT NULL, expires_at bigint NOT NULL
);
CREATE TABLE public.analytics_embed_grants (
 hash varchar(64) PRIMARY KEY, user_id bigint, token_id bigint, token_ref varchar(64),
 scope_hash varchar(64), role integer, auth_version bigint, page varchar(32),
 parent varchar(512), bill_write boolean, expires_at bigint
);
GRANT SELECT ON public.options,public.user_access_tokens,public.analytics_embed_grants TO analytics_reader;
INSERT INTO public.user_access_tokens VALUES
 (1,105,repeat('1',64),'["log:read"]',0),
 (2,105,repeat('2',64),'["log:read","billing:write"]',0),
 (3,105,repeat('3',64),'["log:read"]',extract(epoch from now())::bigint-1),
 (4,101,repeat('4',64),'["log:read"]',0),
 (5,103,repeat('5',64),'["log:read"]',0),
 (6,104,repeat('6',64),'["log:read"]',0);
INSERT INTO public.analytics_embed_grants VALUES
 (encode(sha256(convert_to('analytics-embed-grant-v1|aeg_'||repeat('a',64),'UTF8')),'hex'),105,1,repeat('1',64),encode(sha256(convert_to('["log:read"]','UTF8')),'hex'),100,1,'bills','https://ops.example.test',false,extract(epoch from now())::bigint+120),
 (encode(sha256(convert_to('analytics-embed-grant-v1|aeg_'||repeat('b',64),'UTF8')),'hex'),105,2,repeat('2',64),encode(sha256(convert_to('["log:read","billing:write"]','UTF8')),'hex'),100,1,'bills','https://ops.example.test',true,extract(epoch from now())::bigint+120),
 (encode(sha256(convert_to('analytics-embed-grant-v1|aeg_'||repeat('c',64),'UTF8')),'hex'),105,3,repeat('3',64),encode(sha256(convert_to('["log:read"]','UTF8')),'hex'),100,1,'bills','https://ops.example.test',false,extract(epoch from now())::bigint+120),
 (encode(sha256(convert_to('analytics-embed-grant-v1|aeg_'||repeat('d',64),'UTF8')),'hex'),105,9,repeat('9',64),encode(sha256(convert_to('["log:read"]','UTF8')),'hex'),100,1,'bills','https://ops.example.test',false,extract(epoch from now())::bigint+120),
 (encode(sha256(convert_to('analytics-embed-grant-v1|aeg_'||repeat('e',64),'UTF8')),'hex'),105,1,repeat('1',64),encode(sha256(convert_to('["log:read","billing:write"]','UTF8')),'hex'),100,1,'bills','https://ops.example.test',true,extract(epoch from now())::bigint+120),
 (encode(sha256(convert_to('analytics-embed-grant-v1|aeg_'||repeat('f',64),'UTF8')),'hex'),101,4,repeat('4',64),encode(sha256(convert_to('["log:read"]','UTF8')),'hex'),100,1,'bills','https://ops.example.test',false,extract(epoch from now())::bigint+120),
 (encode(sha256(convert_to('analytics-embed-grant-v1|aeg_'||repeat('0',64),'UTF8')),'hex'),103,5,repeat('5',64),encode(sha256(convert_to('["log:read"]','UTF8')),'hex'),100,1,'bills','https://ops.example.test',false,extract(epoch from now())::bigint+120),
 (encode(sha256(convert_to('analytics-embed-grant-v1|aeg_'||repeat('1',64),'UTF8')),'hex'),104,6,repeat('6',64),encode(sha256(convert_to('["log:read"]','UTF8')),'hex'),100,1,'bills','https://ops.example.test',false,extract(epoch from now())::bigint+120),
 (encode(sha256(convert_to('analytics-embed-grant-v1|aeg_'||repeat('2',64),'UTF8')),'hex'),105,1,repeat('1',64),encode(sha256(convert_to('["log:read"]','UTF8')),'hex'),100,2,'bills','https://ops.example.test',false,extract(epoch from now())::bigint+120),
 (encode(sha256(convert_to('analytics-embed-grant-v1|aeg_'||repeat('3',64),'UTF8')),'hex'),105,1,repeat('1',64),encode(sha256(convert_to('["log:read"]','UTF8')),'hex'),100,1,'bills','https://ops.example.test',false,extract(epoch from now())::bigint-1),
 (encode(sha256(convert_to('analytics-embed-grant-v1|aeg_'||repeat('4',64),'UTF8')),'hex'),105,1,repeat('2',64),encode(sha256(convert_to('["log:read"]','UTF8')),'hex'),100,1,'bills','https://ops.example.test',false,extract(epoch from now())::bigint+120),
 (encode(sha256(convert_to('analytics-embed-grant-v1|aeg_'||repeat('5',64),'UTF8')),'hex'),101,4,repeat('4',64),encode(sha256(convert_to('["log:read"]','UTF8')),'hex'),10,1,'error-governance','https://ops.example.test',false,extract(epoch from now())::bigint+120),
 (encode(sha256(convert_to('analytics-embed-grant-v1|aeg_'||repeat('6',64),'UTF8')),'hex'),105,1,repeat('1',64),encode(sha256(convert_to('["log:read"]','UTF8')),'hex'),100,1,'overview','https://ops.example.test',false,extract(epoch from now())::bigint+120);
