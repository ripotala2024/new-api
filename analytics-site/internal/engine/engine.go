// Package engine performs a local, bounded DuckDB/Parquet round-trip smoke.
package engine

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "github.com/duckdb/duckdb-go/v2"
)

func literal(path string)string{return "'"+strings.ReplaceAll(path,"'","''")+"'"}

// Smoke uses only synthetic data in a caller-created private temporary directory.
func Smoke(ctx context.Context,root string,memoryMB int)(string,error){
	if memoryMB<128||memoryMB>500{return "",fmt.Errorf("invalid memory limit")}
	db,err:=sql.Open("duckdb","");if err!=nil{return "",err};defer db.Close()
	db.SetMaxOpenConns(1);db.SetMaxIdleConns(1)
	if err=os.MkdirAll(filepath.Join(root,"immutable"),0700);err!=nil{return "",err}
	temp:=filepath.Join(root,"spill");if err=os.MkdirAll(temp,0700);err!=nil{return "",err}
	for _,q:=range []string{"SET threads=1",fmt.Sprintf("SET memory_limit='%dMB'",memoryMB),"SET temp_directory="+literal(temp),"SET max_temp_directory_size='256MB'","SET autoinstall_known_extensions=false","SET autoload_known_extensions=false"}{
		if _,err=db.ExecContext(ctx,q);err!=nil{return "",err}
	}
	rel:=filepath.Join("immutable","fixture.parquet");path:=filepath.Join(root,rel)
	if _,err=db.ExecContext(ctx,"COPY (SELECT i AS log_id, i * 2 AS quota FROM range(100) t(i)) TO "+literal(path)+" (FORMAT PARQUET, COMPRESSION ZSTD)");err!=nil{return "",err}
	var count,sum int64
	if err=db.QueryRowContext(ctx,"SELECT count(*),sum(quota) FROM read_parquet("+literal(path)+")").Scan(&count,&sum);err!=nil{return "",err}
	if count!=100||sum!=9900{return "",fmt.Errorf("Parquet round-trip mismatch")}
	return rel,nil
}
