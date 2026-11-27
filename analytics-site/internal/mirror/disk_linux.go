package mirror
import("errors";"syscall")
func checkFree(path string)error{
	var stat syscall.Statfs_t
	if err:=syscall.Statfs(path,&stat);err!=nil{return errors.New("cannot read data disk capacity")}
	if uint64(stat.Bavail)*uint64(stat.Bsize)<512*1024*1024{return errors.New("data disk low water mark; sync paused by guard")}
	return nil
}
