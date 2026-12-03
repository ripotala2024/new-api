//go:build !linux
package mirror
func checkFree(path string)error{return nil}

func storageCapacity(path string)(uint64,uint64,bool){return 0,0,false}
