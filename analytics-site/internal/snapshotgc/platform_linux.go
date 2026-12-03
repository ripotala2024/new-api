//go:build linux

package snapshotgc

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

func metadata(st os.FileInfo)(fileMeta,error){
	v,ok:=st.Sys().(*syscall.Stat_t)
	if !ok||v.Blocks<0{return fileMeta{},errors.New("cannot inspect snapshot inode")}
	return fileMeta{Dev:uint64(v.Dev),Ino:v.Ino,Links:uint64(v.Nlink),Blocks:v.Blocks,Size:st.Size(),Mtime:st.ModTime().UnixNano(),Ctime:v.Ctim.Sec*1e9+v.Ctim.Nsec},nil
}
var mountEscape=regexp.MustCompile(`\\[0-7]{3}`)
func checkMounts(root string)error{
	f,e:=os.Open("/proc/self/mountinfo");if e!=nil{return e};defer f.Close()
	scan:=bufio.NewScanner(f);scan.Buffer(make([]byte,4096),1<<20)
	for scan.Scan(){
		fields:=strings.Fields(scan.Text());if len(fields)<6{return errors.New("invalid mountinfo")}
		mount:=mountEscape.ReplaceAllStringFunc(fields[4],func(s string)string{n,_:=strconv.ParseUint(s[1:],8,8);return string(byte(n))})
		for _,sub:=range []string{"immutable","manifests"}{
			base:=filepath.Join(root,sub)
			if mount==base||strings.HasPrefix(mount,base+string(os.PathSeparator)){return errors.New("nested mount in snapshot store")}
		}
	}
	return scan.Err()
}
