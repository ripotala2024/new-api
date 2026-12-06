package mirror

import (
	"archive/tar"
 "bytes"
 "bufio"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	backupManifestVersion = 1
	backupHistoryVersion  = 1
	backupHistoryFile     = "backup-runs.json"
	backupDefaultLocalDir = "/backup/analytics-site"
	backupDefaultRegion   = "us-east-1"
	maxBackupArchiveSize int64 = 5 * 1024 * 1024 * 1024
 maxBackupExpandedSize int64 = 32 * 1024 * 1024 * 1024
 maxBackupManifestSize int64 = 8 * 1024 * 1024
 maxBackupEntries = 50000
)

type BackupConfig struct {
	Target        string `json:"target"`
	LocalDir      string `json:"local_dir,omitempty"`
	S3Endpoint    string `json:"s3_endpoint,omitempty"`
	S3Bucket      string `json:"s3_bucket,omitempty"`
	S3Prefix      string `json:"s3_prefix,omitempty"`
	S3Region      string `json:"s3_region,omitempty"`
	S3AccessKey   string `json:"-"`
	S3SecretKey   string `json:"-"`
	S3SessionToken string `json:"-"`
	S3PathStyle   bool   `json:"s3_path_style,omitempty"`
	StagingDir    string `json:"-"`
 StagingLimitMB int `json:"-"`
 reserveBytes func() uint64
}

func LoadBackupConfig()(BackupConfig,error){return loadBackupConfigFrom(os.Getenv)}
func loadBackupConfigFrom(get func(string)string) (BackupConfig, error) {
	c := BackupConfig{Target: strings.ToLower(strings.TrimSpace(get("ANALYTICS_BACKUP_TARGET"))), LocalDir: get("ANALYTICS_BACKUP_LOCAL_DIR"), S3Endpoint: strings.TrimRight(strings.TrimSpace(get("ANALYTICS_BACKUP_S3_ENDPOINT")), "/"), S3Bucket: strings.TrimSpace(get("ANALYTICS_BACKUP_S3_BUCKET")), S3Prefix: strings.Trim(get("ANALYTICS_BACKUP_S3_PREFIX"), "/"), StagingDir: strings.TrimSpace(get("ANALYTICS_BACKUP_STAGING_DIR")), S3Region: strings.TrimSpace(get("ANALYTICS_BACKUP_S3_REGION")), S3AccessKey: get("ANALYTICS_BACKUP_S3_ACCESS_KEY"), S3SecretKey: get("ANALYTICS_BACKUP_S3_SECRET_KEY"), S3SessionToken: get("ANALYTICS_BACKUP_S3_SESSION_TOKEN")}
	if c.Target == "" {
		c.Target = "none"
	}
	if c.LocalDir == "" {
		c.LocalDir = backupDefaultLocalDir
	}
	if c.S3Region == "" {
		c.S3Region = backupDefaultRegion
	}
	c.S3PathStyle = true
	if raw := get("ANALYTICS_BACKUP_S3_PATH_STYLE"); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return BackupConfig{}, errors.New("ANALYTICS_BACKUP_S3_PATH_STYLE must be true or false")
		}
		c.S3PathStyle = v
	}
	if raw:=get("ANALYTICS_BACKUP_STAGING_MAX_MB");raw!=""{
  n,e:=strconv.Atoi(raw);if e!=nil||n<1||n>5120{return BackupConfig{},errors.New("ANALYTICS_BACKUP_STAGING_MAX_MB must be 1..5120")}
  c.StagingLimitMB=n
 }
 return c, c.Validate()
}

func (c BackupConfig) Validate() error {
 if c.StagingLimitMB<0||c.StagingLimitMB>5120{return errors.New("invalid backup staging budget")}
 switch c.Target {
	case "none":
		return nil
	case "local":
		if c.LocalDir == "" || filepath.IsAbs(c.LocalDir) == false {
			return errors.New("ANALYTICS_BACKUP_LOCAL_DIR must be an absolute directory")
		}
		return nil
	case "s3":
		u, err := url.Parse(c.S3Endpoint)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			return errors.New("ANALYTICS_BACKUP_S3_ENDPOINT must be an http(s) URL")
		}
		if c.S3Bucket == "" || strings.ContainsAny(c.S3Bucket, "/\\") || c.S3AccessKey == "" || c.S3SecretKey == "" {
			return errors.New("S3 backup requires bucket, access key and secret key")
		}
		if strings.ContainsAny(c.S3Prefix, "\x00\r\n") || c.S3Prefix == "." || c.S3Prefix == ".." || strings.HasPrefix(c.S3Prefix, "../") || strings.Contains(c.S3Prefix, "/../") || path.Clean(c.S3Prefix) != c.S3Prefix {
			return errors.New("ANALYTICS_BACKUP_S3_PREFIX contains an unsafe path")
		}
		if c.S3Region == "" || strings.ContainsAny(c.S3Region, " \t\r\n") {
			return errors.New("S3 backup region is invalid")
		}
  if err:=validateOSSBackupEndpoint(c,u);err!=nil{return err}
		return nil
	default:
		return errors.New("ANALYTICS_BACKUP_TARGET must be none, local or s3")
	}
}

type BackupFile struct {
	Path   string `json:"path"`
	Role   string `json:"role"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type BackupManifest struct {
	FormatVersion int          `json:"format_version"`
	BackupID      string       `json:"backup_id"`
	SnapshotID    string       `json:"snapshot_id"`
	CreatedAt     int64        `json:"created_at"`
	Compression   string       `json:"compression"`
	Files         []BackupFile `json:"files"`
}

type BackupRecord struct {
	BackupID      string `json:"backup_id"`
	SnapshotID    string `json:"snapshot_id"`
	CreatedAt     int64  `json:"created_at"`
	Target        string `json:"target"`
	Object        string `json:"object"`
	ArchivePath   string `json:"archive_path,omitempty"`
	Bytes         int64  `json:"bytes"`
	SHA256        string `json:"sha256"`
	Files         int    `json:"files"`
 Format string `json:"format,omitempty"`
 UploadedBytes int64 `json:"uploaded_bytes,omitempty"`
 ReusedBytes int64 `json:"reused_bytes,omitempty"`
}

type backupHistory struct {
	Version int            `json:"version"`
	Records []BackupRecord `json:"records"`
}

type backupSource struct {
	ArchivePath string
	Role        string
	FilePath    string
	Data        []byte
}

func (s *Store) pinBackupManifest(ctx context.Context, id string) (Manifest, error) {
	if err := s.acquire(withResourceTask(ctx,resourceMaintenance)); err != nil {
		return Manifest{}, err
	}
	defer s.release()
	if id == "" || id == "latest" {
		return s.Current(), nil
	}
	m, err := s.Version(id)
	if err != nil {
		return Manifest{}, err
	}
	return m, nil
}

func (s *Store) Backup(ctx context.Context, cfg BackupConfig, snapshotID string) (BackupRecord, error) {
	m, err := s.pinBackupManifest(ctx, snapshotID)
	if err != nil {
		return BackupRecord{}, err
	}
	return s.backupArchive(ctx, cfg, m, m.ID == s.Current().ID)
}

func (s *Store) backupArchive(ctx context.Context, cfg BackupConfig, m Manifest, includeMetadata bool) (BackupRecord, error) {
	var result BackupRecord
	if err := cfg.Validate(); err != nil {
		return result, err
	}
	if cfg.Target == "none" {
		return result, errors.New("BACKUP_NOT_CONFIGURED")
	}
	if cfg.StagingDir == "" {
		cfg.StagingDir = filepath.Join(s.Root, ".backup-staging")
	}
	if !filepath.IsAbs(cfg.StagingDir) {
		return result, errors.New("ANALYTICS_BACKUP_STAGING_DIR must be an absolute directory")
	}
	// A local backup stages in its target directory and renames on the same
 // filesystem. Never hold two full temporary archives.
 if cfg.Target=="local"{cfg.StagingDir=cfg.LocalDir}
 if err:=backupStagePath(s.Root,cfg.StagingDir);err!=nil{return result,err}
 if cfg.reserveBytes==nil{cfg.reserveBytes=s.backupReserve}
 backupID := fmt.Sprintf("backup-%019d", time.Now().UnixNano())
	sources, err := collectBackupSources(ctx, s.Root, m, includeMetadata)
	if err != nil {
		return result, err
	}
	archive, index, err := createBackupArchive(ctx, cfg, backupID, m.ID, sources)
	if err != nil {
		return result, err
	}
	defer os.Remove(archive)
 // Verify the archive against both the pinned in-memory snapshot and the
 // original manifest inside the archive before publication or upload.
 if err=validateBackupSnapshot(index,m);err!=nil{return result,err}
 reportBackupProgress(ctx, "verifying_archive", backupProgress{TotalFiles: len(index.Files), HashedFiles: len(index.Files), ProcessedFiles: len(index.Files)})
 verified,err:=verifyBackupArchiveContext(ctx,archive);if err!=nil{return result,err}
 if verified.SnapshotID!=m.ID||verified.BackupID!=backupID{return result,errors.New("archive identity mismatch")}
 if err=validateBackupSnapshot(verified,m);err!=nil{return result,err}
 archiveName := fmt.Sprintf("analytics-site-%s-%s.tar.gz", m.ID, backupID)
	stat, err := os.Stat(archive)
	if err != nil {
		return result, err
	}
	archiveHash, err := fileSHA256(ctx, archive)
	if err != nil {
		return result, err
	}
	if err := beginBackupPublish(ctx); err != nil {
		return result, err
	}
	result = BackupRecord{BackupID: backupID, SnapshotID: m.ID, CreatedAt: time.Now().Unix(), Target: cfg.Target, Bytes: stat.Size(), SHA256: archiveHash, Files: len(index.Files)}
	switch cfg.Target {
	case "local":
		if err := os.MkdirAll(cfg.LocalDir, 0700); err != nil {
			return BackupRecord{}, err
		}
		dest := filepath.Join(cfg.LocalDir, archiveName)
  if err:=os.Rename(archive,dest);err!=nil{return BackupRecord{},err}
  if err:=syncBootstrapDir(cfg.LocalDir);err!=nil{return BackupRecord{},err}
  result.ArchivePath=dest
  result.Object=archiveName
	case "s3":
		key := s3BackupKey(cfg.S3Prefix, m.ID, archiveName)
		if err := putS3Object(ctx, cfg, key, archive, stat.Size(), archiveHash); err != nil {
			return BackupRecord{}, err
		}
		result.Object = key
	}
	if err := appendBackupRecord(s.Root, result); err != nil {
		return result, err
	}
	return result, nil
}

func collectBackupSources(ctx context.Context, root string, m Manifest, includeMetadata bool) ([]backupSource, error) {
	seen := map[string]bool{}
	addFile := func(rel, role string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !safeArchivePath(rel) || seen[rel] {
			return errors.New("invalid or duplicate backup path: " + rel)
		}
		p := filepath.Join(root, filepath.FromSlash(rel))
  realRoot,e:=filepath.EvalSymlinks(root);if e!=nil{return e}
  resolved,e:=filepath.EvalSymlinks(p);if e!=nil{return e}
  if resolved!=filepath.Join(realRoot,filepath.FromSlash(rel)){return errors.New("symlink in backup source path")}
		st, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() {
			return errors.New("backup source is not a regular file: " + rel)
		}
		seen[rel] = true
		return nil
	}
	if !validBackupSnapshotID(m.ID) {
		return nil, errors.New("invalid snapshot id")
	}
	manifestRel := filepath.ToSlash(filepath.Join("manifests", m.ID+".json"))
	if err := addFile(manifestRel, "manifest"); err != nil {
  return nil, err
 }
 original,err:=readSmallBackupFile(filepath.Join(root,manifestRel),maxBackupManifestSize);if err!=nil{return nil,err}
 var originalManifest Manifest
 if err=json.Unmarshal(original,&originalManifest);err!=nil{return nil,err}
 a,_:=json.Marshal(originalManifest);b,_:=json.Marshal(m)
 if string(a)!=string(b){return nil,errors.New("pinned snapshot and original manifest disagree")}
	for _, f := range m.Files {
		if !strings.HasPrefix(filepath.ToSlash(f.Path), "immutable/") {
			return nil, errors.New("snapshot contains non-immutable path")
		}
		if err := addFile(f.Path, "snapshot"); err != nil {
			return nil, err
		}
	}
	// CURRENT is synthesized for the pinned snapshot. A historical backup must
	// restore to the selected snapshot, rather than whatever was current later.
	current := []byte(m.ID + "\n")
	sources := []backupSource{{ArchivePath: "CURRENT", Role: "current", Data: current}}
	for rel := range seen {
		role := "metadata"
		if rel == manifestRel {
			role = "manifest"
		} else {
			role = "snapshot"
		}
		if role=="manifest"{sources=append(sources,backupSource{ArchivePath:rel,Role:role,Data:original})}else{
   sources = append(sources, backupSource{ArchivePath: rel, Role: role, FilePath: filepath.Join(root, filepath.FromSlash(rel))})
  }
	}
	if includeMetadata {
		for _, name := range []string{"MODE", "SOURCE_IDENTITY", sourceSiteFile, "bootstrap.json", "bootstrap-binding.json", "restore-binding.json"} {
			p := filepath.Join(root, name)
			if _, err := os.Stat(p); err == nil {
				if err := addFile(name, "metadata"); err != nil {
					return nil, err
				}
				sources = append(sources, backupSource{ArchivePath: name, Role: "metadata", FilePath: p})
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
	}
	// Keep archive order stable so repeated backups are easy to compare.
	sort.SliceStable(sources[1:], func(i, j int) bool { return sources[i+1].ArchivePath < sources[j+1].ArchivePath })
	return sources, nil
}

func safeArchivePath(p string) bool {
	if strings.ContainsAny(p,"\\\r\n\x00")||len(p)>1024{return false}
 p = filepath.ToSlash(p)
 return p != "" && p != "." && !strings.HasPrefix(p, "/") && path.Clean(p) == p && p != ".." && !strings.HasPrefix(p, "../") && !strings.ContainsRune(p, '\x00')
}

func sourceBytes(ctx context.Context, src backupSource) (int64, string, error) {
	if src.Data != nil {
		h := sha256.Sum256(src.Data)
		return int64(len(src.Data)), hex.EncodeToString(h[:]), nil
	}
	st, err := os.Stat(src.FilePath)
	if err != nil {
		return 0, "", err
	}
	if !st.Mode().IsRegular() {
		return 0, "", errors.New("backup source is not a regular file")
	}
	h, err := fileSHA256(ctx, src.FilePath)
	return st.Size(), h, err
}

func createBackupArchive(ctx context.Context, cfg BackupConfig, backupID, snapshotID string, sources []backupSource) (string, BackupManifest, error) {
	var index BackupManifest
	index = BackupManifest{FormatVersion: backupManifestVersion, BackupID: backupID, SnapshotID: snapshotID, CreatedAt: time.Now().Unix(), Compression: "gzip"}
	progress := backupProgress{TotalFiles: len(sources), RemainingFiles: len(sources)}
	reportBackupProgress(ctx, "hashing", progress)
	for _, src := range sources {
		if err := ctx.Err(); err != nil {
			return "", index, err
		}
		size, hash, err := sourceBytes(ctx, src)
		if err != nil {
			return "", index, err
		}
		index.Files = append(index.Files, BackupFile{Path: src.ArchivePath, Role: src.Role, Size: size, SHA256: hash})
		progress.HashedFiles++
		reportBackupProgress(ctx, "hashing", progress)
	}
	if err:=validateBackupIndex(index);err!=nil{return "",index,err}
 // Reject a known bad input before spending disk space writing the archive.
 for _,src:=range sources{if src.Role=="manifest"{
  raw:=src.Data
  if raw==nil{var e error;raw,e=readSmallBackupFile(src.FilePath,maxBackupManifestSize);if e!=nil{return "",index,e}}
  var original Manifest
  if e:=json.Unmarshal(raw,&original);e!=nil{return "",index,e}
  if e:=validateBackupSnapshot(index,original);e!=nil{return "",index,e}
 }}
 manifestBytes, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		return "", index, err
	}
	manifestBytes = append(manifestBytes, '\n')
 if int64(len(manifestBytes))>maxBackupManifestSize{return "",index,errBackupArchiveLimit}
	// Stage on the analytics data volume so a small container /tmp tmpfs does
	// not cap archive size. The staging directory is outside the manifest
	// inventory and is removed after upload or local atomic copy.
	tempDir := cfg.StagingDir
	if tempDir == "" {
		tempDir = os.TempDir()
	}
	if err := os.MkdirAll(tempDir, 0700); err != nil {
		return "", index, err
	}
	if cfg.Target == "local" {
		if err := os.MkdirAll(cfg.LocalDir, 0700); err != nil {
			return "", index, err
		}
	}
	reportBackupProgress(ctx, "packing", progress)
	budget,err:=backupStageBudget(tempDir,cfg);if err!=nil{return "",index,err}
 f, err := os.CreateTemp(tempDir, ".analytics-backup-*.tar.gz")
	if err != nil {
		return "", index, err
	}
	name := f.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(name)
		}
	}()
	guard:=&backupBudgetWriter{ctx:ctx,w:f,remaining:budget,free:func()(uint64,bool){_,free,ok:=storageCapacity(tempDir);return free,ok},reserve:cfg.reserveBytes}
 gz := gzip.NewWriter(guard)
	tw := tar.NewWriter(gz)
	if err = writeTarBytes(tw, "backup-manifest.json", manifestBytes); err != nil {
		_ = tw.Close()
		_ = gz.Close()
		_ = f.Close()
		return "", index, err
	}
	for _, src := range sources {
		if err = ctx.Err(); err != nil {
			_ = tw.Close()
			_ = gz.Close()
			_ = f.Close()
			return "", index, err
		}
		if src.Data != nil {
			err = writeTarBytes(tw, src.ArchivePath, src.Data)
		} else {
			err = writeTarFile(ctx, tw, src.ArchivePath, src.FilePath, index.Files)
		}
		if err != nil {
			_ = tw.Close()
			_ = gz.Close()
			_ = f.Close()
			return "", index, err
		}
		progress.ProcessedFiles++
		progress.RemainingFiles--
		reportBackupProgress(ctx, "packing", progress)
	}
	if err = tw.Close(); err == nil {
  err = gz.Close()
 }else{_ = gz.Close()}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", index, err
	}
	ok = true
	return name, index, nil
}

func writeTarBytes(tw *tar.Writer, name string, data []byte) error {
	if !safeArchivePath(name) {
		return errors.New("invalid archive path")
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(data)), ModTime: time.Unix(0, 0).UTC(), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}

func writeTarFile(ctx context.Context, tw *tar.Writer, name, file string, entries []BackupFile) error {
	if !safeArchivePath(name) {
		return errors.New("invalid archive path")
	}
	st, err := os.Stat(file)
	if err != nil {
		return err
	}
	if err = tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: st.Size(), ModTime: time.Unix(0, 0).UTC(), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(tw, backupContextReader{ctx: ctx, r: f})
	closeErr := f.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	// Recheck the source after the copy. Manifest-referenced files are
	// immutable; a mutation here means the backup must be discarded.
	for _, entry := range entries {
		if entry.Path == name {
			size, hash, e := sourceBytes(ctx, backupSource{FilePath: file})
			if e != nil {
				return e
			}
			if size != entry.Size || hash != entry.SHA256 {
				return errors.New("backup source changed while archiving: " + name)
			}
			break
		}
	}
	return nil
}

func copyFileAtomic(src, dest string) error {
	dir := filepath.Dir(dest)
	f, err := os.CreateTemp(dir, ".analytics-backup-copy-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	in, err := os.Open(src)
	if err != nil {
		f.Close()
		return err
	}
	_, copyErr := io.Copy(f, in)
	_ = in.Close()
	if copyErr == nil {
		copyErr = f.Sync()
	}
	if closeErr := f.Close(); copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		return copyErr
	}
	return os.Rename(tmp, dest)
}

func fileSHA256(ctx context.Context, name string) (string, error) {
	f, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, backupContextReader{ctx: ctx, r: f}); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func appendBackupRecord(root string, record BackupRecord) error {
	var history backupHistory
	if data, err := os.ReadFile(filepath.Join(root, backupHistoryFile)); err == nil {
		if json.Unmarshal(data, &history) != nil {
			return errors.New("invalid backup history")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	history.Version = backupHistoryVersion
	history.Records = append(history.Records, record)
	if len(history.Records) > 100 {
		history.Records = history.Records[len(history.Records)-100:]
	}
	return durableJSON(filepath.Join(root, backupHistoryFile), history)
}

func (s *Store) BackupRecords() []BackupRecord {
	data, err := os.ReadFile(filepath.Join(s.Root, backupHistoryFile))
	if err != nil {
		return []BackupRecord{}
	}
	var history backupHistory
	if json.Unmarshal(data, &history) != nil || history.Version != backupHistoryVersion {
		return []BackupRecord{}
	}
	out := append([]BackupRecord(nil), history.Records...)
	return out
}

func (s *Store) LastBackup() *BackupRecord {
	records := s.BackupRecords()
	if len(records) == 0 {
		return nil
	}
	last := records[len(records)-1]
	return &last
}

func s3BackupKey(prefix, snapshotID, name string) string {
	parts := []string{}
	if prefix != "" {
		parts = append(parts, strings.Trim(prefix, "/"))
	}
	parts = append(parts, "snapshots", snapshotID, name)
	return path.Join(parts...)
}

func putS3Object(ctx context.Context, cfg BackupConfig, key, file string, size int64, payloadHash string) error {
	if size > maxBackupArchiveSize {
		return errors.New("S3 single-upload limit exceeded; use multipart uploader for archives over 5 GiB")
	}
	u, err := backupS3URL(cfg,key)
	if err != nil {return err}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u.String(), f)
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", "application/gzip")
	req.Header.Set("x-amz-content-sha256", payloadHash)
	signAWSRequest(req, cfg, payloadHash, time.Now().UTC())
	resp, err := backupS3Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("S3 upload failed with HTTP %d", resp.StatusCode)
	}
	return nil
}

func signAWSRequest(req *http.Request, cfg BackupConfig, payloadHash string, now time.Time) {
	amzDate := now.UTC().Format("20060102T150405Z")
	shortDate := now.UTC().Format("20060102")
	req.Header.Set("x-amz-date", amzDate)
	if cfg.S3SessionToken != "" {
		req.Header.Set("x-amz-security-token", cfg.S3SessionToken)
	}
	host := req.URL.Host
	canonicalHeaders := "host:" + strings.ToLower(host) + "\n" + "x-amz-content-sha256:" + payloadHash + "\n" + "x-amz-date:" + amzDate + "\n"
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"
 if tag:=req.Header.Get("If-Match");tag!=""{
  canonicalHeaders="host:"+strings.ToLower(host)+"\nif-match:"+tag+"\nx-amz-content-sha256:"+payloadHash+"\nx-amz-date:"+amzDate+"\n"
  signedHeaders="host;if-match;x-amz-content-sha256;x-amz-date"
 }
	if cfg.S3SessionToken != "" {
		canonicalHeaders += "x-amz-security-token:" + cfg.S3SessionToken + "\n"
		signedHeaders += ";x-amz-security-token"
	}
	canonicalURI := req.URL.EscapedPath()
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	canonicalRequest := strings.Join([]string{req.Method, canonicalURI, req.URL.RawQuery, canonicalHeaders, signedHeaders, payloadHash}, "\n")
	scope := shortDate + "/" + cfg.S3Region + "/s3/aws4_request"
	stringToSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(sha256Bytes([]byte(canonicalRequest)))
	kDate := hmacSHA256([]byte("AWS4"+cfg.S3SecretKey), []byte(shortDate))
	kRegion := hmacSHA256(kDate, []byte(cfg.S3Region))
	kService := hmacSHA256(kRegion, []byte("s3"))
	kSigning := hmacSHA256(kService, []byte("aws4_request"))
	signature := hex.EncodeToString(hmacSHA256(kSigning, []byte(stringToSign)))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+cfg.S3AccessKey+"/"+scope+", SignedHeaders="+signedHeaders+", Signature="+signature)
}

func sha256Bytes(data []byte) []byte {
	h := sha256.Sum256(data)
	return h[:]
}

func hmacSHA256(key, data []byte) []byte {
	h := hmac.New(sha256.New, key)
	_, _ = h.Write(data)
	return h.Sum(nil)
}

// VerifyBackupArchive validates bytes and cross-checks the embedded original
// snapshot manifest. It is not a recovery/lineage or Parquet semantic test.
func VerifyBackupArchive(name string) (BackupManifest, error) {
 return verifyBackupArchiveContext(context.Background(),name)
}
func verifyBackupArchiveContext(ctx context.Context,name string)(BackupManifest,error){
 f,e:=os.Open(name);if e!=nil{return BackupManifest{},e};defer f.Close()
 st,e:=f.Stat();if e!=nil{return BackupManifest{},e};if !st.Mode().IsRegular()||st.Size()>maxBackupArchiveSize{return BackupManifest{},errBackupArchiveLimit}
 return VerifyBackupStream(ctx,f)
}
func validBackupSnapshotID(id string)bool{
 if len(id)!=26||!strings.HasPrefix(id,"mirror-"){return false}
 for _,c:=range id[7:]{if c<'0'||c>'9'{return false}}
 return true
}
func validBackupDigest(v string)bool{
 if len(v)!=64||strings.ToLower(v)!=v{return false}
 _,e:=hex.DecodeString(v);return e==nil
}
func backupMetadataPath(p string)bool{
 switch p{case "settings.json","currency.json","sync-runs.json","MODE","SOURCE_IDENTITY",sourceSiteFile,"bootstrap.json","bootstrap-binding.json","restore-binding.json":return true}
 return false
}
func validateBackupIndex(index BackupManifest)error{
 if index.FormatVersion!=backupManifestVersion||!validBackupSnapshotID(index.SnapshotID)||index.BackupID==""||index.Compression!="gzip"||len(index.Files)<3||len(index.Files)>maxBackupEntries{return errors.New("unsupported or incomplete backup manifest")}
 seen:=map[string]bool{};var total int64
 manifestPath:="manifests/"+index.SnapshotID+".json"
 for _,f:=range index.Files{
  if !safeArchivePath(f.Path)||seen[f.Path]||f.Size<0||!validBackupDigest(f.SHA256){return errors.New("invalid backup file entry")}
  if f.Size>maxBackupExpandedSize-total{return errBackupArchiveLimit};total+=f.Size;seen[f.Path]=true
  switch f.Role{
  case "current":if f.Path!="CURRENT"||f.Size>128{return errors.New("invalid CURRENT entry")}
  case "manifest":if f.Path!=manifestPath||f.Size>maxBackupManifestSize{return errors.New("invalid original manifest entry")}
  case "snapshot":if _,_,ok:=pathKindDay(f.Path);!ok{return errors.New("invalid snapshot data entry")}
  case "metadata":if !backupMetadataPath(f.Path)||f.Size>maxBackupManifestSize{return errors.New("invalid backup metadata entry")}
  default:return errors.New("unknown backup file role")
  }
 }
 if !seen["CURRENT"]||!seen[manifestPath]{return errors.New("missing CURRENT or original snapshot manifest")}
 return nil
}
func validateBackupSnapshot(index BackupManifest,m Manifest)error{
 if m.ID!=index.SnapshotID||m.SchemaVersion!=1||m.RuleVersion!=RuleVersion||m.Timezone!="Asia/Shanghai"||m.Sequence<=0||m.Progress==nil||len(m.Files)==0||(m.Parent!=""&&!validBackupSnapshotID(m.Parent))||(m.Bulk!=nil&&!validBulkCheckpoint(m.Bulk)){return errors.New("incompatible original snapshot manifest")}
 byPath:=map[string]BackupFile{}
 for _,f:=range index.Files{if f.Role=="snapshot"{byPath[f.Path]=f}}
 for _,f:=range m.Files{
  if !safeArchivePath(f.Path)||f.Rows<0||!validBackupDigest(f.SHA256){return errors.New("invalid original snapshot file")}
  archived,ok:=byPath[f.Path]
  if !ok||archived.SHA256!=f.SHA256{return errors.New("archive disagrees with original snapshot file inventory or checksum")}
  delete(byPath,f.Path)
 }
 if len(byPath)!=0{return errors.New("archive contains data not referenced by original snapshot")}
 return nil
}
func readSmallBackupFile(name string,limit int64)([]byte,error){
 f,e:=os.Open(name);if e!=nil{return nil,e};defer f.Close()
 b,e:=io.ReadAll(io.LimitReader(f,limit+1));if e!=nil{return nil,e};if int64(len(b))>limit{return nil,errBackupArchiveLimit};return b,nil
}
type backupContextReader struct{ctx context.Context;r io.Reader}
func(r backupContextReader) Read(p []byte)(int,error){if e:=r.ctx.Err();e!=nil{return 0,e};return r.r.Read(p)}

// Stream directly from HTTP or a local file: no extraction or disk staging.
// Bound compressed bytes, decompressed bytes, index size and entry count,
// reject trailing gzip members and check the gzip footer/CRC.
func VerifyBackupStream(ctx context.Context,src io.Reader)(BackupManifest,error){
 return processBackupStream(ctx,src,nil,nil)
}

// A restore consumer receives only validated, allowlisted regular entries.
// It must consume exactly entry.Size bytes. No directory is activated here.
func processBackupStream(ctx context.Context,src io.Reader,onIndex func(BackupManifest)error,consume func(BackupFile,io.Reader)error)(BackupManifest,error){
 var index BackupManifest
 compressed:=&io.LimitedReader{R:backupContextReader{ctx,src},N:maxBackupArchiveSize+1}
 input:=bufio.NewReader(compressed)
 gz,e:=gzip.NewReader(input);if e!=nil{return index,e};defer gz.Close();gz.Multistream(false)
 expanded:=&io.LimitedReader{R:gz,N:maxBackupExpandedSize+1}
 tr:=tar.NewReader(expanded)
 h,e:=tr.Next();if e!=nil||h.Name!="backup-manifest.json"||h.Typeflag!=tar.TypeReg||h.Size<1||h.Size>maxBackupManifestSize{return index,errors.New("invalid first backup manifest entry")}
 data,e:=io.ReadAll(io.LimitReader(tr,h.Size));if e!=nil||int64(len(data))!=h.Size{return index,errors.New("truncated backup manifest")}
 if e=json.Unmarshal(data,&index);e!=nil{return index,e}
 if e=validateBackupIndex(index);e!=nil{return index,e}
 if onIndex!=nil{if e=onIndex(index);e!=nil{return index,e}}
 expected:=map[string]BackupFile{}
 for _,f:=range index.Files{expected[f.Path]=f}
 var original Manifest
 currentOK,manifestOK:=false,false
 for{
  h,e=tr.Next()
  if errors.Is(e,io.EOF){break}
  if e!=nil{return index,e}
  entry,ok:=expected[h.Name]
  if !ok||h.Typeflag!=tar.TypeReg||h.Size!=entry.Size{return index,errors.New("unexpected, duplicate, or invalid archive entry")}
  hash:=sha256.New()
  if entry.Role=="current"||entry.Role=="manifest"{
   buf,e:=io.ReadAll(io.TeeReader(io.LimitReader(tr,h.Size),hash));if e!=nil||int64(len(buf))!=h.Size{return index,errors.New("truncated backup metadata")}
   if entry.Role=="current"{if strings.TrimSpace(string(buf))!=index.SnapshotID{return index,errors.New("CURRENT does not name archived snapshot")};currentOK=true}else{
    if e=json.Unmarshal(buf,&original);e!=nil{return index,e};manifestOK=true
   }
   if consume!=nil{if e=consume(entry,bytes.NewReader(buf));e!=nil{return index,e}}
  }else if consume!=nil{
   payload:=&io.LimitedReader{R:io.TeeReader(tr,hash),N:h.Size}
   if e=consume(entry,payload);e!=nil{return index,e}
   if payload.N!=0{return index,io.ErrUnexpectedEOF}
  }else{
   n,e:=io.Copy(hash,io.LimitReader(tr,h.Size));if e!=nil{return index,e};if n!=h.Size{return index,io.ErrUnexpectedEOF}
  }
  if hex.EncodeToString(hash.Sum(nil))!=entry.SHA256{return index,errors.New("backup checksum mismatch")}
  delete(expected,h.Name)
 }
 if len(expected)!=0||!currentOK||!manifestOK{return index,errors.New("backup missing referenced files")}
 // tar EOF can precede gzip EOF. Consume only bounded zero tar padding, then
 // force the decompressor to verify its trailer and reject concatenated data.
 var padding int64;buf:=make([]byte,32*1024)
 for{
  n,e:=expanded.Read(buf);padding+=int64(n)
  if padding>1024*1024||expanded.N<=0{return index,errBackupArchiveLimit}
  for _,v:=range buf[:n]{if v!=0{return index,errors.New("unexpected bytes after tar end")}}
  if errors.Is(e,io.EOF){break};if e!=nil{return index,e}
 }
 if _,e=input.ReadByte();!errors.Is(e,io.EOF){if e!=nil{return index,e};return index,errors.New("trailing compressed archive data")}
 if compressed.N<=0||expanded.N<=0{return index,errBackupArchiveLimit}
 if e=validateBackupSnapshot(index,original);e!=nil{return index,e}
 return index,nil
}

// BackupCLI is deliberately separate from serve: it needs no Redis or PG and
// can be run from a maintenance container against a stopped or read-only data dir.
func BackupCLI(ctx context.Context, args []string, out io.Writer) error {
 if len(args)>0&&args[0]=="rollback-activation"{return activationRollbackCLI(args[1:],out)}
 if len(args)>0&&(args[0]=="list"||args[0]=="restore"||args[0]=="prepare"){return restoreCLI(ctx,args,out)}
	if len(args) > 0 && args[0] == "verify" {
		fs := flag.NewFlagSet("backup verify", flag.ContinueOnError)
		archive := fs.String("archive", "", "archive path")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *archive == "" {
			return errors.New("backup verify requires --archive")
		}
		manifest, err := verifyBackupArchiveContext(ctx,*archive)
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(manifest)
	}
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	if len(args) > 0 && args[0] == "create" {
		args = args[1:]
	}
	snapshotID := fs.String("snapshot", "latest", "snapshot id or latest")
 format:=fs.String("format","archive","archive or objects (cloud only)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return errors.New("usage: analytics-site backup [create] [--snapshot latest|<id>]")
	}
	cfg, err := LoadBackupConfig()
	if err != nil {
		return err
	}
	root := os.Getenv("ANALYTICS_DATA_DIR")
	if root == "" {
		root = "/data"
	}
	memory := 400
	if raw := os.Getenv("ANALYTICS_DUCKDB_MEMORY_MB"); raw != "" {
		if n, e := strconv.Atoi(raw); e == nil && n > 0 {
			memory = n
		}
	}
	// Do not allow an external create command to bypass the running service's
 // backup/verification gate or race backup history updates.
 control:="";automatic:=false;if os.Getenv("ANALYTICS_MODE")=="mirror"{raw:=os.Getenv("ANALYTICS_RESTORE_CONTROL_DIR");control=mirrorRestoreControl(root,raw);automatic=automaticMirrorControl(raw)}
 root,_,unlock,err:=openManagedDataRoot(root,control,bootstrapSource(),automatic);if err!=nil{return err};defer unlock()
 store, err := NewStore(root, memory, 0)
	if err != nil {
		return err
	}
	var record BackupRecord
 switch *format{case "archive":record,err=store.Backup(ctx,cfg,*snapshotID);case "objects":record,err=store.BackupObjects(ctx,cfg,*snapshotID);default:return errors.New("invalid backup format")}
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(record)
}

