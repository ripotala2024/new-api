package mirror
import("errors";"os";"path/filepath";"syscall")
func lockRoot(root string)(func(),error){
 f,e:=os.OpenFile(filepath.Join(root,"WRITER.lock"),os.O_CREATE|os.O_RDWR,0600);if e!=nil{return nil,e}
 if e=syscall.Flock(int(f.Fd()),syscall.LOCK_EX|syscall.LOCK_NB);e!=nil{f.Close();return nil,errors.New("analytics data directory already has a writer")}
 return func(){_ = syscall.Flock(int(f.Fd()),syscall.LOCK_UN);_ = f.Close()},nil
}
