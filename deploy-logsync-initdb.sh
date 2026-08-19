#!/bin/bash
# 日志同步联调环境：在同一 PG 实例内额外建目标站库（srcdb 由 POSTGRES_DB 创建）。
set -e

# --dbname 必须显式指定：psql 默认连与用户同名的库（root），该库不存在。
psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<-EOSQL
	CREATE DATABASE dstdb;
EOSQL
