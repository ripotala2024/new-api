// Snapshot GC operates only on the immutable warehouse and manifest index.
// It must be called under the process writer lock; online callers must also
// fence publication and new leases during Sweep. No DuckDB or PG is involved.
package snapshotgc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	Keep = 8
	Grace = 30 * time.Minute
	maxEntries = 150000
	maxManifestBytes = 16 << 20
)

var idPattern = regexp.MustCompile("^mirror-[0-9]{19}$")
var digestPattern = regexp.MustCompile("^[a-f0-9]{64}$")
var dayPattern = regexp.MustCompile("^[0-9]{4}-[0-9]{2}-[0-9]{2}$")

func Sequence(id string) (int64, bool) {
	if !idPattern.MatchString(id) { return 0, false }
	n, e := strconv.ParseInt(id[7:], 10, 64)
	return n, e == nil && n > 0
}

type File struct {
	Path string
	SHA256 string
	Rows int64
}
type manifest struct {
	ID string
	Parent string
	SchemaVersion int
	RuleVersion string
	Timezone string
	Files []File
	Sequence int64 `json:"sequence"`
	GeneratedAt int64 `json:"generated_at"`
	Progress map[string]json.RawMessage `json:"progress"`
	Bulk json.RawMessage `json:"bulk_checkpoint"`
}

// Roots includes the current and every still-issued in-memory version.
// Floor protects all generations at/after the oldest active lease, including
// intermediate versions not present in the bounded in-memory version cache.
type Roots struct {
	Current string
	Known map[string][]File
	Floor int64
}
type Stats struct {
	Current string `json:"current"`
	RetainedManifests int `json:"retained_manifests"`
	ExpiredManifests int `json:"expired_manifests"`
	UnreferencedParquet int `json:"unreferenced_parquet"`
	ActiveFiles int `json:"active_files"`
	ProtectedFiles int `json:"protected_files"`
	TotalBytes int64 `json:"total_bytes"`
	ActiveBytes int64 `json:"active_bytes"`
	ProtectedBytes int64 `json:"protected_bytes"`
	ReclaimableBytes int64 `json:"reclaimable_bytes"`
	OtherBytes int64 `json:"other_bytes"`
	PlanSHA256 string `json:"plan_sha256"`
}
type fileMeta struct {
	Dev, Ino, Links uint64
	Blocks, Size, Mtime, Ctime int64
}
type Plan struct {
	Stats Stats
	roots Roots
	manifests, files map[string]fileMeta
	emptyDirs []string
	root string
}
// Authorization is an immutable server-side copy of the reviewed candidates.
// Subsequent scans may remove only these exact file identities; newly expired
// manifests remain roots for the duration of the authorized bulk operation.
type Authorization struct {
 root string
 manifests, files map[string]fileMeta
 dirs map[string]bool
}
func(p *Plan) Authorize()*Authorization{
 a:=&Authorization{root:p.root,manifests:map[string]fileMeta{},files:map[string]fileMeta{},dirs:map[string]bool{}}
 for k,v:=range p.manifests{a.manifests[k]=v}
 for k,v:=range p.files{a.files[k]=v}
 for _,d:=range p.emptyDirs{a.dirs[d]=true}
 return a
}
func(a *Authorization) permits(candidates map[string]fileMeta,rel string,meta fileMeta)bool{
 expected,ok:=candidates[rel]
 return ok&&expected==meta
}
var ErrRootsChanged=errors.New("snapshot GC roots changed")

type Result struct {
	RemovedManifests int `json:"removed_manifests"`
	RemovedParquet int `json:"removed_parquet"`
	RemovedDirs int `json:"removed_dirs"`
	More bool `json:"more"`
}
type inode struct{ dev, ino uint64 }
type usage struct {
	bytes int64
	links, seen, candidates uint64
	class int
}
func check(ctx context.Context) error { return ctx.Err() }
func readCurrent(root string) (string,error) {
	path := filepath.Join(root,"CURRENT")
	st,e:=regular(path);if e!=nil{return "",e};if st.Size()>128{return "",errors.New("oversized CURRENT")}
	b,e:=os.ReadFile(path);if e!=nil{return "",e}
	id:=strings.TrimSpace(string(b));if _,ok:=Sequence(id);!ok{return "",errors.New("invalid CURRENT")}
	return id,nil
}
func safeRoot(root string) error {
	if !filepath.IsAbs(root)||filepath.Clean(root)!=root{return errors.New("invalid data root")}
	real,e:=filepath.EvalSymlinks(root);if e!=nil||real!=root{return errors.New("symlinked data root")}
	for _,p:=range strings.Split(root,string(os.PathSeparator)){if p==".restore-staging"||p==".restore-previous"{return errors.New("restore data root refused")}}
	for _,name:=range []string{"RESTORE_PENDING","BOOTSTRAP_INCOMPLETE","PROMOTE_DATA_ROOT.json"}{
		if _,e=os.Lstat(filepath.Join(root,name));!errors.Is(e,os.ErrNotExist){return errors.New("maintenance state present or unreadable")}
	}
	return checkMounts(root)
}
func safeRef(rel string) bool {
	return rel!="" && filepath.Clean(rel)==rel && !filepath.IsAbs(rel) &&
		strings.HasPrefix(rel,"immutable"+string(os.PathSeparator)) &&
		filepath.Ext(rel)==".parquet" && !strings.ContainsAny(rel,"\x00\r\n")
}
func recognized(rel string) bool {
	if !safeRef(rel){return false}
	p:=strings.Split(rel,string(os.PathSeparator))
	return len(p)==5&&recognizedDir(p[:4])
}
func recognizedDir(p []string)bool{
	if len(p)<2||len(p)>4||p[0]!="immutable"{return false}
	if _,ok:=Sequence(p[1]);!ok{return false}
	if len(p)==2{return true}
	switch p[2]{case "common","login","drawing","task","rank-state","overview-state":default:return false}
	return len(p)==3||dayPattern.MatchString(p[3])
}
func load(root,id string) (manifest,error) {
	var m manifest
	p:=filepath.Join(root,"manifests",id+".json")
	st,e:=regular(p);if e!=nil{return m,e}
	if st.Size()>maxManifestBytes{return m,errors.New("protected manifest exceeds GC budget")}
	f,e:=os.Open(p);if e!=nil{return m,e};defer f.Close()
	b,e:=io.ReadAll(io.LimitReader(f,maxManifestBytes+1));if e!=nil{return m,e}
	if len(b)>maxManifestBytes{return m,errors.New("protected manifest exceeds GC budget")}
	if e=json.Unmarshal(b,&m);e!=nil{return m,e}
	seq,ok:=Sequence(id)
	if !ok||m.ID!=id||m.Sequence!=seq||m.SchemaVersion!=1||m.RuleVersion!="mirror-test-v1"||m.Timezone!="Asia/Shanghai"||m.GeneratedAt<=0||m.Progress==nil||len(m.Files)==0{return m,fmt.Errorf("invalid protected manifest %s",id)}
	if m.Parent!=""{p,ok:=Sequence(m.Parent);if !ok||p>=seq{return m,errors.New("invalid manifest ancestry")}}
	return m,nil
}
func sameFiles(a,b []File)bool{
	if len(a)!=len(b){return false}
	for i:=range a{if a[i]!=b[i]{return false}}
	return true
}
func recent(m fileMeta,cutoff time.Time)bool{return m.Mtime>=cutoff.UnixNano()||m.Ctime>=cutoff.UnixNano()}
func Build(ctx context.Context, root string, roots Roots, now time.Time)(*Plan,error){
 return build(ctx,root,roots,now,nil)
}
// BuildAuthorized recomputes current reachability without expanding the approved
// set. Unapproved or changed manifests are marked as additional roots.
func BuildAuthorized(ctx context.Context,root string,roots Roots,now time.Time,a *Authorization)(*Plan,error){
 if a==nil||a.root!=root{return nil,errors.New("snapshot GC authorization missing or root changed")}
 return build(ctx,root,roots,now,a)
}
func build(ctx context.Context, root string, roots Roots, now time.Time,a *Authorization)(*Plan,error){
	if e:=safeRoot(root);e!=nil{return nil,e}
	cur,e:=readCurrent(root);if e!=nil{return nil,e}
	if cur!=roots.Current{return nil,ErrRootsChanged}
	if seq,ok:=Sequence(cur);!ok||roots.Floor<=0||roots.Floor>seq{return nil,errors.New("invalid root snapshot or lease floor")}
	if _,ok:=roots.Known[cur];!ok{return nil,errors.New("current in-memory manifest missing")}
	cutoff:=now.Add(-Grace)
	p:=&Plan{Stats:Stats{Current:cur},roots:roots,manifests:map[string]fileMeta{},files:map[string]fileMeta{},root:root}
	entries:=map[string]fileMeta{}
	inventory:=map[string]fileMeta{}
	keep:=map[string]bool{}
	dirs:=[]string{}
	rootInfo,e:=os.Lstat(root);if e!=nil{return nil,e}
	rootMeta,e:=metadata(rootInfo);if e!=nil{return nil,e}
	count:=0
	// The walk rejects symlinks, nonregular objects and nested mounts even
	// if they are not deletion candidates. Never follow unknown paths.
	for _,sub:=range []string{"manifests","immutable"}{
		base:=filepath.Join(root,sub)
		st,e:=os.Lstat(base);if e!=nil||!st.IsDir(){return nil,errors.New("missing snapshot directory")}
		e=filepath.WalkDir(base,func(path string,d os.DirEntry,walkErr error)error{
			if walkErr!=nil{return walkErr};if e:=check(ctx);e!=nil{return e}
			count++;if count>maxEntries{return errors.New("snapshot inventory exceeds GC entry budget")}
			st,e:=d.Info();if e!=nil{return e};fm,e:=metadata(st);if e!=nil{return e}
			if fm.Dev!=rootMeta.Dev{return errors.New("nested snapshot filesystem")}
			rel,e:=filepath.Rel(root,path);if e!=nil{return e}
			if d.IsDir(){if path!=base{if sub=="manifests"{return errors.New("unexpected manifest subdirectory")};dirs=append(dirs,rel)};return nil}
			if !st.Mode().IsRegular(){return fmt.Errorf("unsafe snapshot path %s",rel)}
			if sub=="manifests"{
				if strings.HasPrefix(d.Name(),".candidate-"){inventory[rel]=fm;return nil}
				id:=strings.TrimSuffix(d.Name(),".json");seq,ok:=Sequence(id)
				if !ok||d.Name()!=id+".json"{return errors.New("unknown manifest entry")}
				entries[id]=fm
				if recent(fm,cutoff)||seq>=cutoff.UnixNano()||seq>=roots.Floor||(a!=nil&&!a.permits(a.manifests,rel,fm)){keep[id]=true}
			}
			inventory[rel]=fm
			return nil
		})
		if e!=nil{return nil,e}
	}
	if _,ok:=entries[cur];!ok{return nil,errors.New("CURRENT manifest missing")}
	for id:=range roots.Known{if _,ok:=entries[id];!ok{return nil,errors.New("issued manifest missing")};keep[id]=true}
	marked:=map[string]File{}
	classes:=map[string]int{}
	loaded:=map[string]bool{}
	mark:=func(id string)(string,error){
		if e:=check(ctx);e!=nil{return "",e}
		m,e:=load(root,id);if e!=nil{return "",e}
		if a,ok:=roots.Known[id];ok&&!sameFiles(a,m.Files){return "",errors.New("in-memory manifest differs from disk")}
		if id==cur&&len(m.Bulk)>0&&string(m.Bulk)!="null"{return "",errors.New("bulk checkpoint present")}
		seen:=map[string]bool{}
		class:=2;if id==cur{class=3}
		for _,f:=range m.Files{
			if e:=check(ctx);e!=nil{return "",e}
			if !safeRef(f.Path)||!digestPattern.MatchString(f.SHA256)||f.Rows<0||seen[f.Path]{return "",errors.New("invalid protected file reference")}
			seen[f.Path]=true
			if _,ok:=inventory[f.Path];!ok{return "",fmt.Errorf("protected file missing: %s",f.Path)}
			if v,ok:=marked[f.Path];ok&&v!=f{return "",errors.New("conflicting immutable reference")}
			marked[f.Path]=f
			if classes[f.Path]<class{classes[f.Path]=class}
		}
		loaded[id]=true;keep[id]=true
		classes[filepath.Join("manifests",id+".json")]=class
		if id==cur{p.Stats.ActiveFiles=len(m.Files)}
		return m.Parent,nil
	}
	id:=cur
	for i:=0;i<Keep&&id!="";i++{
		if _,ok:=entries[id];!ok{break} // valid restored archives need not contain their parent
		id,e=mark(id);if e!=nil{return nil,e}
	}
	for id:=range keep{if !loaded[id]{if _,e=mark(id);e!=nil{return nil,e}}}
	p.Stats.RetainedManifests=len(keep);p.Stats.ProtectedFiles=len(marked)
	for id,fm:=range entries{if !keep[id]{p.manifests[filepath.Join("manifests",id+".json")]=fm}}
	for rel,fm:=range inventory{
		if e:=check(ctx);e!=nil{return nil,e}
		if !recognized(rel)||recent(fm,cutoff){continue}
		seq,_:=Sequence(strings.Split(rel,string(os.PathSeparator))[1])
		if seq>=cutoff.UnixNano()||classes[rel]>0||(a!=nil&&!a.permits(a.files,rel,fm)){continue}
		p.files[rel]=fm
	}
	// Empty directories are removed only with rmdir semantics; paths are
	// never recursively removed. Recent/retained version directories stay.
	for _,rel:=range dirs{
		parts:=strings.Split(rel,string(os.PathSeparator))
		if !recognizedDir(parts){continue};seq,ok:=Sequence(parts[1]);if ok&&seq<cutoff.UnixNano()&&!keep[parts[1]]&&(a==nil||a.dirs[rel]){p.emptyDirs=append(p.emptyDirs,rel)}
	}
	groups:=map[inode]usage{}
	for rel,fm:=range inventory{
		k:=inode{fm.Dev,fm.Ino};g:=groups[k]
		if g.seen!=0&&(g.links!=fm.Links||g.bytes!=fm.Blocks*512){return nil,errors.New("inode changed during inventory")}
		g.links=fm.Links;g.bytes=fm.Blocks*512;g.seen++
		if _,ok:=p.manifests[rel];ok{g.candidates++}
		if _,ok:=p.files[rel];ok{g.candidates++}
		if classes[rel]>g.class{g.class=classes[rel]}
		groups[k]=g
	}
	for _,g:=range groups{
		p.Stats.TotalBytes+=g.bytes
		switch{case g.class==3:p.Stats.ActiveBytes+=g.bytes
		case g.class==2:p.Stats.ProtectedBytes+=g.bytes
		case g.candidates==g.seen&&g.seen==g.links:p.Stats.ReclaimableBytes+=g.bytes
		default:p.Stats.OtherBytes+=g.bytes}
	}
	p.Stats.ExpiredManifests=len(p.manifests);p.Stats.UnreferencedParquet=len(p.files)
	// Fingerprint the complete approved candidate set and retention policy.
	h:=sha256.New();enc:=json.NewEncoder(h)
	if e=enc.Encode(struct{Current string;Floor int64;Keep map[string]bool;Manifests,Files map[string]fileMeta}{cur,roots.Floor,keep,p.manifests,p.files});e!=nil{return nil,e}
	p.Stats.PlanSHA256=hex.EncodeToString(h.Sum(nil))
	return p,nil
}
func keys(m map[string]fileMeta)[]string{a:=make([]string,0,len(m));for k:=range m{a=append(a,k)};sort.Strings(a);return a}
func syncDir(p string)error{f,e:=os.Open(p);if e!=nil{return e};defer f.Close();return f.Sync()}

// Sweep removes at most limit entries. The caller must hold both the
// publication gate and lease fence. Only the original plan's paths are used.
// Every expired manifest must be removed and fsynced before data is unlinked.
// A crash or partial run can leave garbage but cannot remove protected data.
func(p *Plan) Sweep(ctx context.Context,roots Roots,limit int)(r Result,err error){
	if limit<1{return r,errors.New("invalid GC batch")}
	if roots.Current!=p.roots.Current||roots.Floor<p.roots.Floor{return r,ErrRootsChanged}
	for id,files:=range roots.Known{old,ok:=p.roots.Known[id];if !ok||!sameFiles(old,files){return r,ErrRootsChanged}}
	if e:=safeRoot(p.root);e!=nil{return r,e}
	cur,e:=readCurrent(p.root);if e!=nil{return r,e};if cur!=roots.Current{return r,ErrRootsChanged}
	// Recheck candidate identity before unlink. Never compare nlink after
	// another unlink of the same inode; precheck the bounded batch first.
	validate:=func(rel string,want fileMeta)error{
		full:=filepath.Join(p.root,rel);real,e:=filepath.EvalSymlinks(full);if e!=nil||real!=full{return errors.New("GC candidate path changed")};st,e:=regular(full);if e!=nil{return e};got,e:=metadata(st);if e!=nil{return e};if got!=want{return errors.New("GC candidate changed")};return nil
	}
	ms:=keys(p.manifests)
	if len(ms)>limit{ms=ms[:limit]}
	fs:=[]string{}
	if len(ms)==len(p.manifests){fs=keys(p.files);if len(fs)>limit-len(ms){fs=fs[:limit-len(ms)]}}
	for _,rel:=range ms{if e=check(ctx);e!=nil{return r,e};if e=validate(rel,p.manifests[rel]);e!=nil{return r,e}}
	for _,rel:=range fs{if e=check(ctx);e!=nil{return r,e};if e=validate(rel,p.files[rel]);e!=nil{return r,e}}
	for _,rel:=range ms{
		if e=check(ctx);e!=nil{err=e;break}
		if e=os.Remove(filepath.Join(p.root,rel));e!=nil{err=e;break};r.RemovedManifests++
	}
	if r.RemovedManifests>0{if e=syncDir(filepath.Join(p.root,"manifests"));e!=nil{return r,e}}
	if err!=nil{return r,err}
	if r.RemovedManifests<len(p.manifests){r.More=true;return r,nil}
	touched:=map[string]bool{}
	for _,rel:=range fs{
		if e=check(ctx);e!=nil{err=e;break}
		full:=filepath.Join(p.root,rel);if e=os.Remove(full);e!=nil{err=e;break}
		r.RemovedParquet++;touched[filepath.Dir(full)]=true
	}
	for d:=range touched{if e=syncDir(d);e!=nil{return r,e}}
	if err!=nil{return r,err}
	left:=limit-r.RemovedManifests-r.RemovedParquet
	sort.Slice(p.emptyDirs,func(i,j int)bool{return len(p.emptyDirs[i])>len(p.emptyDirs[j])})
	for _,rel:=range p.emptyDirs{
		if left<=0||ctx.Err()!=nil{break}
		path:=filepath.Join(p.root,rel)
		real,e:=filepath.EvalSymlinks(path);if e!=nil||real!=path{continue}
		// os.Remove on a directory must not be allowed to unlink a symlink.
		st,e:=os.Lstat(path);if e!=nil||!st.IsDir(){continue}
		if e=os.Remove(path);e==nil{left--;r.RemovedDirs++;if e=syncDir(filepath.Dir(path));e!=nil{return r,e}}
	}
	r.More=r.RemovedParquet<len(p.files)||left==0||ctx.Err()!=nil
	return r,ctx.Err()
}
func regular(path string)(os.FileInfo,error){
	st,e:=os.Lstat(path);if e!=nil{return nil,e}
	if !st.Mode().IsRegular(){return nil,errors.New("nonregular snapshot file")}
	return st,nil
}
