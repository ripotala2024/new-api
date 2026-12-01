// Package snapshot is an offline P1 prototype of durable manifest publication.
// The caller owns the directory and must serialize all writers. P2 adds a process
// lock, reader leases, GC, semantic validation, and rollback; none is implied here.
package snapshot

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type File struct {
	Path string
	SHA256 string
	Rows int64
}
type Checkpoint struct {
	CreatedAt int64
	LogID int64
}
type Manifest struct {
	ID string
	Parent string
	SchemaVersion int
	RuleVersion string
	Timezone string
	Checkpoint Checkpoint
	Files []File
}
var safeID=regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$")

func Digest(path string) (string,error) {
	f,err:=os.Open(path); if err!=nil{return "",err};defer f.Close()
	h:=sha256.New();if _,err=io.Copy(h,f);err!=nil{return "",err}
	return hex.EncodeToString(h.Sum(nil)),nil
}

func validate(root string,m Manifest) error {return validateKnown(root,m,nil)}
func validateKnown(root string,m Manifest,known map[string]File) error {
	if !safeID.MatchString(m.ID) || (m.Parent!="" && !safeID.MatchString(m.Parent)) || m.SchemaVersion!=1 || m.RuleVersion=="" || m.Timezone!="Asia/Shanghai" || len(m.Files)==0 || m.Checkpoint.CreatedAt<0 || m.Checkpoint.LogID<0 {return errors.New("invalid manifest metadata")}
	seen:=map[string]bool{}
	for _,f:=range m.Files {
		clean:=filepath.Clean(f.Path)
		if f.Path!=clean || !strings.HasPrefix(clean,"immutable"+string(filepath.Separator)) || filepath.IsAbs(clean) || filepath.Ext(clean)!=".parquet" || f.Rows<0 || seen[clean] { return errors.New("invalid manifest file") }
		seen[clean]=true
		full:=filepath.Join(root,clean)
		resolved,err:=filepath.EvalSymlinks(full);if err!=nil{return err}
		realRoot,err:=filepath.EvalSymlinks(root);if err!=nil{return err}
		if resolved!=filepath.Join(realRoot,clean){return errors.New("symlink in snapshot data path")}
		info,err:=os.Stat(full);if err!=nil{return err};if !info.Mode().IsRegular(){return errors.New("not a regular file")}
		if old,ok:=known[clean];ok&&old==f{continue}
		sum,err:=Digest(full);if err!=nil{return err};if sum!=f.SHA256{return fmt.Errorf("checksum mismatch: %s",clean)}
	}
	return nil
}

func syncDir(dir string)error{f,e:=os.Open(dir);if e!=nil{return e};defer f.Close();return f.Sync()}
func durableWrite(dir,name string,data []byte)error{
	f,err:=os.CreateTemp(dir,".candidate-*");if err!=nil{return err}
	tmp:=f.Name();defer os.Remove(tmp);defer f.Close()
	if _,err=f.Write(data);err!=nil{return err}
	if err=f.Sync();err!=nil{return err}
	if err=f.Close();err!=nil{return err}
	if err=os.Rename(tmp,filepath.Join(dir,name));err!=nil{return err}
	return syncDir(dir)
}

func Load(root string)(Manifest,error){
	b,e:=os.ReadFile(filepath.Join(root,"CURRENT"));if e!=nil{return Manifest{},e}
	id:=strings.TrimSpace(string(b));if !safeID.MatchString(id){return Manifest{},errors.New("invalid CURRENT")}
	return LoadID(root,id)
}
func LoadID(root,id string)(Manifest,error){
 if !safeID.MatchString(id){return Manifest{},errors.New("invalid snapshot ID")}
 b,e:=os.ReadFile(filepath.Join(root,"manifests",id+".json"));if e!=nil{return Manifest{},e}
 var m Manifest;if e=json.Unmarshal(b,&m);e!=nil{return m,e};if m.ID!=id{return m,errors.New("manifest ID mismatch")}
 return m,validate(root,m)
}

// Publish verifies local immutable files before the atomic CURRENT replacement.
// An error after rename may mean the new pointer is visible: always reload CURRENT.
// No production semantic validation is claimed by the checksum-only P1 prototype.
func Publish(root string,m Manifest)error{
	if err:=validate(root,m);err!=nil{return err}
	previous,err:=Load(root)
	if err!=nil && !errors.Is(err,os.ErrNotExist){return err}
	// Missing CURRENT is the only acceptable initial state, not a missing referenced file.
	if err!=nil {if _,statErr:=os.Stat(filepath.Join(root,"CURRENT"));!errors.Is(statErr,os.ErrNotExist){return err}}
	if m.Parent!=previous.ID || m.ID==previous.ID{return errors.New("parent mismatch")}
	if err=os.MkdirAll(filepath.Join(root,"manifests"),0700);err!=nil{return err}
	dir:=filepath.Join(root,"manifests")
	if _,err=os.Stat(filepath.Join(dir,m.ID+".json"));!errors.Is(err,os.ErrNotExist){return errors.New("manifest ID already exists or cannot be checked")}
	for _,f:=range m.Files {
		path:=filepath.Join(root,f.Path)
		h,e:=os.Open(path);if e!=nil{return e};e=h.Sync();h.Close();if e!=nil{return e}
		for d:=filepath.Dir(path);d!=root;d=filepath.Dir(d){if e=syncDir(d);e!=nil{return e};if d==filepath.Dir(d){return errors.New("root must be absolute")}}
	}
	data,err:=json.Marshal(m);if err!=nil{return err}
	if err=durableWrite(dir,m.ID+".json",data);err!=nil{return err}
	if err=syncDir(root);err!=nil{return err}
	return durableWrite(root,"CURRENT",[]byte(m.ID+"\n"))
}

// PublishExtended uses a previously verified in-process manifest and includes
// caller metadata in the same immutable manifest. The service must own the
// directory with a single process writer; existing immutable files are trusted
// until a full startup/maintenance checksum pass.
func PublishExtended(root string,previous,m Manifest,data []byte)error{
	var decoded Manifest
	if err:=json.Unmarshal(data,&decoded);err!=nil{return err}
	// Check the base manifest and the extended payload agree, including file list.
	a,_:=json.Marshal(decoded);b,_:=json.Marshal(m)
	if string(a)!=string(b){return errors.New("extended manifest mismatch")}
	known:=map[string]File{};for _,f:=range previous.Files{known[f.Path]=f}
	if err:=validateKnown(root,m,known);err!=nil{return err}
	current,err:=os.ReadFile(filepath.Join(root,"CURRENT"))
	if previous.ID==""{if !errors.Is(err,os.ErrNotExist){return errors.New("unexpected current pointer")}}else if err!=nil||strings.TrimSpace(string(current))!=previous.ID{return errors.New("current pointer changed")}
	if m.Parent!=previous.ID||m.ID==previous.ID{return errors.New("parent mismatch")}
	dir:=filepath.Join(root,"manifests");if err=os.MkdirAll(dir,0700);err!=nil{return err}
	if _,err=os.Stat(filepath.Join(dir,m.ID+".json"));!errors.Is(err,os.ErrNotExist){return errors.New("manifest exists")}
	for _,f:=range m.Files{
		if old,ok:=known[f.Path];ok&&old==f{continue}
		path:=filepath.Join(root,f.Path);h,e:=os.Open(path);if e!=nil{return e};e=h.Sync();h.Close();if e!=nil{return e}
		for d:=filepath.Dir(path);d!=root;d=filepath.Dir(d){if e=syncDir(d);e!=nil{return e};if d==filepath.Dir(d){return errors.New("invalid root")}}
	}
	if err=durableWrite(dir,m.ID+".json",data);err!=nil{return err};if err=syncDir(root);err!=nil{return err}
	return durableWrite(root,"CURRENT",[]byte(m.ID+"\n"))
}
