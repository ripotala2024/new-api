package mirror
import("errors";"syscall")
func storageCapacity(path string)(total,free uint64,ok bool){
	var stat syscall.Statfs_t
	if syscall.Statfs(path,&stat)!=nil{return 0,0,false}
	return uint64(stat.Blocks)*uint64(stat.Bsize),uint64(stat.Bavail)*uint64(stat.Bsize),true
}
func checkFree(path string)error{
	var stat syscall.Statfs_t
	if err:=syscall.Statfs(path,&stat);err!=nil{return errors.New("cannot read data disk capacity")}
	if uint64(stat.Bavail)*uint64(stat.Bsize)<512*1024*1024{return errors.New("data disk low water mark; sync paused by guard")}
	return nil
}
