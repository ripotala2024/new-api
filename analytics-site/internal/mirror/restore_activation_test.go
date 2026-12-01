//go:build linux

package mirror

import (
 "os"
 "path/filepath"
 "testing"
)

func TestManagedActivationPaths(t *testing.T){
 base:=t.TempDir()
 rel:=filepath.Join(".restore-staging","restore-fixture")
 next:=filepath.Join(base,rel)
 if e:=os.MkdirAll(next,0700);e!=nil{t.Fatal(e)}
 for k,v:=range map[string]string{"CURRENT":newID(1)+"\n","MODE":"mirror\n","SOURCE_IDENTITY":"fixture\n"}{if e:=os.WriteFile(filepath.Join(next,k),[]byte(v),0600);e!=nil{t.Fatal(e)}}
 if e:=writeDataActivation(base,rel,".");e!=nil{t.Fatal(e)}
 a,found,e:=readDataActivation(base)
 if e!=nil||!found||a.Active!=rel||a.Previous!="."{t.Fatalf("activation %+v %v",a,e)}
 root,control,unlock,e:=openManagedDataRoot(base,base)
 if e!=nil{t.Fatal(e)}
 if root!=next||control!=base{t.Fatalf("selected %s %s",root,control)}
 if _,_,u,e:=openManagedDataRoot(base,base);e==nil{u();t.Fatal("second managed writer accepted")}
 unlock()
 for _,p:=range []string{"../escape","/tmp","", "x/../y"}{
  if _,e:=managedRootPath(base,p,false);e==nil{t.Fatalf("accepted %q",p)}
 }
 if e:=os.Symlink(next,filepath.Join(base,"alias"));e!=nil{t.Fatal(e)}
 if _,e:=managedRootPath(base,"alias",true);e==nil{t.Fatal("symlink accepted")}
 if e:=os.Remove(filepath.Join(next,"CURRENT"));e!=nil{t.Fatal(e)}
 if _,_,u,e:=openManagedDataRoot(base,base);e==nil{u();t.Fatal("missing CURRENT silently initialized")}
 if e:=os.RemoveAll(next);e!=nil{t.Fatal(e)}
 if _,_,u,e:=openManagedDataRoot(base,base);e==nil{u();t.Fatal("missing activation target silently recreated")}
 if _,e:=os.Stat(next);!os.IsNotExist(e){t.Fatal("missing target was created")}
}
