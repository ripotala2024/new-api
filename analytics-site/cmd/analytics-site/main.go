// Independent analytics mirror-test executable; explicit serve mode only.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"path/filepath"
	"time"

	"github.com/QuantumNous/new-api/analytics-site/internal/cache"
	"github.com/QuantumNous/new-api/analytics-site/internal/config"
	"github.com/QuantumNous/new-api/analytics-site/internal/engine"
	"github.com/QuantumNous/new-api/analytics-site/internal/limits"
	"github.com/QuantumNous/new-api/analytics-site/internal/mirror"
	"github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)

// version is injected at image build time with -ldflags "-X main.version=..."
// so the Portal shows the same version as the image tag; local builds report dev.
var version = "dev"

func run()error{
	mirror.ConfigureProcessResources()
 if len(os.Args)>=2&&os.Args[1]=="config"{return mirror.RuntimeConfigCLI(os.Args[2:],os.Stdout)}
 if len(os.Args)==2&&os.Args[1]=="serve"{return mirror.ServeManaged(portalAssets(),version)}
 if len(os.Args)==2&&os.Args[1]=="version"{fmt.Println("analytics-site",version);return nil}
 // Offline tooling reads the same saved deployment overlay. Explicit smoke
 // and benchmark commands remain isolated from runtime configuration.
 if len(os.Args)>=2&&(os.Args[1]=="backup"||os.Args[1]=="bootstrap"||os.Args[1]=="check"){
  if e:=mirror.ApplyRuntimeEnvironment();e!=nil{return e}
 }
	if len(os.Args)>=2&&os.Args[1]=="rank-bench"{
  ctx,cancel:=signal.NotifyContext(context.Background(),os.Interrupt,syscall.SIGTERM);defer cancel()
  return mirror.RankBenchCLI(ctx,os.Args[2:],os.Stdout)
 }
 if len(os.Args)>=2&&os.Args[1]=="backup"{
		ctx,cancel:=signal.NotifyContext(context.Background(),os.Interrupt,syscall.SIGTERM);defer cancel()
		return mirror.BackupCLI(ctx,os.Args[2:],os.Stdout)
	}
	if len(os.Args)>=2&&os.Args[1]=="bootstrap"{
		ctx,cancel:=signal.NotifyContext(context.Background(),os.Interrupt,syscall.SIGTERM);defer cancel()
		return mirror.BootstrapCLI(ctx,os.Args[2:],os.Stdout)
	}
	if len(os.Args)!=2{return fmt.Errorf("usage: analytics-site check|smoke|serve|version|rank-bench|backup|bootstrap build|verify|rebind (explicit authorized source)")}
	cfg,err:=config.Load();if err!=nil{return err}
	switch os.Args[1]{
	case "check":
		return json.NewEncoder(os.Stdout).Encode(cfg)
	case "smoke":
		url:=os.Getenv("ANALYTICS_TEST_REDIS_URL")
		if url==""{return fmt.Errorf("explicit isolated ANALYTICS_TEST_REDIS_URL required")}
		root,err:=os.MkdirTemp("","analytics-p1-");if err!=nil{return err};defer os.RemoveAll(root)
		ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
		rel,err:=engine.Smoke(ctx,root,cfg.DuckDBMemoryMB);if err!=nil{return err}
		hash,err:=snapshot.Digest(filepath.Join(root,rel));if err!=nil{return err}
		m:=snapshot.Manifest{ID:"p1-fixture",SchemaVersion:1,RuleVersion:"ranking-v1",Timezone:cfg.Timezone,Files:[]snapshot.File{{Path:rel,SHA256:hash,Rows:100}}}
		if err=snapshot.Publish(root,m);err!=nil{return err}
		if _,err=snapshot.Load(root);err!=nil{return err}
		deltaRoot,err:=os.MkdirTemp(root,"delta-");if err!=nil{return err}
		report,err:=engine.DeltaSmoke(ctx,deltaRoot,cfg.DuckDBMemoryMB);if err!=nil{return err}
		if err=json.NewEncoder(os.Stdout).Encode(report);err!=nil{return err}
		paced,err:=limits.SmokeFileCopy(ctx,root,int64(cfg.IOBytesPerSecond),int64(cfg.IOOpsPerSecond));if err!=nil{return err}
		if err=json.NewEncoder(os.Stdout).Encode(paced);err!=nil{return err}
		if err=cache.Smoke(ctx,url);err!=nil{return err}
		fmt.Println("PASS synthetic Parquet/manifest/delta/paced-copy/Redis smoke; NOT a production or scale acceptance")
		return nil
	default:return fmt.Errorf("unsupported command")
	}
}
func main(){if err:=run();err!=nil{fmt.Fprintln(os.Stderr,err);os.Exit(1)}}
