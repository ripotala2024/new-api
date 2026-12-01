package mirror

import (
 "testing"
 "os"
 "path/filepath"
)

func TestRestoreSourceSiteMetadata(t *testing.T){
 root:=t.TempDir()
 if e:=validateSourceSite(root,"legacy");e!=nil{t.Fatal(e)}
 if e:=persistSourceSite(root,"site-a");e!=nil{t.Fatal(e)}
 if e:=validateSourceSite(root,"site-b");e==nil{t.Fatal("different stable site accepted")}
 if e:=persistSourceSite(root,"site-b");e==nil{t.Fatal("different stable site overwritten")}
 if e:=validateSourceSite(root,"site-a");e!=nil{t.Fatal(e)}
 if e:=os.WriteFile(filepath.Join(root,sourceSiteFile),[]byte("{}"),0600);e!=nil{t.Fatal(e)}
 if e:=validateSourceSite(root,"site-a");e==nil{t.Fatal("invalid site metadata accepted")}
}
