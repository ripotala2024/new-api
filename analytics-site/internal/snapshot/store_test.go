package snapshot

import (
	"os"
	"path/filepath"
	"testing"
)

func fixture(t *testing.T,root,name,id,parent string) Manifest {
	t.Helper()
	rel:=filepath.Join("immutable",name+".parquet")
	if err:=os.MkdirAll(filepath.Join(root,"immutable"),0700);err!=nil{t.Fatal(err)}
	// Opaque bytes test publication mechanics only, not Parquet validity.
	path:=filepath.Join(root,rel)
	if err:=os.WriteFile(path,[]byte(name),0600);err!=nil{t.Fatal(err)}
	sum,err:=Digest(path);if err!=nil{t.Fatal(err)}
	return Manifest{ID:id,Parent:parent,SchemaVersion:1,RuleVersion:"ranking-v1",Timezone:"Asia/Shanghai",Files:[]File{{Path:rel,SHA256:sum,Rows:1}}}
}
func TestPublishAndFailedCandidate(t *testing.T){
	root:=t.TempDir();a:=fixture(t,root,"a","s1","")
	if err:=Publish(root,a);err!=nil{t.Fatal(err)}
	b:=fixture(t,root,"b","s2","s1");b.Files[0].SHA256="bad"
	if err:=Publish(root,b);err==nil{t.Fatal("corrupt candidate published")}
	got,err:=Load(root);if err!=nil||got.ID!="s1"{t.Fatalf("%+v %v",got,err)}
	b=fixture(t,root,"b","s2","s1")
	if err:=Publish(root,b);err!=nil{t.Fatal(err)}
	got,err=Load(root);if err!=nil||got.ID!="s2"{t.Fatalf("%+v %v",got,err)}
	if _,err=os.Stat(filepath.Join(root,a.Files[0].Path));err!=nil{t.Fatal("previous data lost",err)}
}
