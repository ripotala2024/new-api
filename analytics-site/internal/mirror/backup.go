package mirror

import (
	"archive/tar"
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
	backupDefaultRegion   = "us-east-1"\n\tmaxBackupArchiveSize int64 = 5 * 1024 * 1024 * 1024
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
}

func LoadBackupConfig() (BackupConfig, error) {
	c := BackupConfig{Target: strings.ToLower(strings.TrimSpace(os.Getenv("ANALYTICS_BACKUP_TARGET"))), LocalDir: os.Getenv("ANALYTICS_BACKUP_LOCAL_DIR"), S3Endpoint: strings.TrimRight(strings.TrimSpace(os.Getenv("ANALYTICS_BACKUP_S3_ENDPOINT")), "/"), S3Bucket: strings.TrimSpace(os.Getenv("ANALYTICS_BACKUP_S3_BUCKET")), S3Prefix: strings.Trim(os.Getenv("ANALYTICS_BACKUP_S3_PREFIX"), "/"), StagingDir: strings.TrimSpace(os.Getenv("ANALYTICS_BACKUP_STAGING_DIR")), S3Region: strings.TrimSpace(os.Getenv("ANALYTICS_BACKUP_S3_REGION")), S3AccessKey: os.Getenv("ANALYTICS_BACKUP_S3_ACCESS_KEY"), S3SecretKey: os.Getenv("ANALYTICS_BACKUP_S3_SECRET_KEY"), S3SessionToken: os.Getenv("ANALYTICS_BACKUP_S3_SESSION_TOKEN")}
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
	if raw := os.Getenv("ANALYTICS_BACKUP_S3_PATH_STYLE"); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return BackupConfig{}, errors.New("ANALYTICS_BACKUP_S3_PATH_STYLE must be true or false")
		}
		c.S3PathStyle = v
	}
	return c, c.Validate()
}

func (c BackupConfig) Validate() error {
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
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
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
	if err := s.acquire(ctx); err != nil {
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
	m, err := s.pinBackupManifest(ctx, snapshotID)
	if err != nil {
		return result, err
	}
	backupID := fmt.Sprintf("backup-%019d", time.Now().UnixNano())
	sources, err := collectBackupSources(s.Root, m, m.ID == s.Current().ID)
	if err != nil {
		return result, err
	}
	archive, index, err := createBackupArchive(ctx, cfg, backupID, m.ID, sources)
	if err != nil {
		return result, err
	}
	archiveName := fmt.Sprintf("analytics-site-%s-%s.tar.gz", m.ID, backupID)
	namedArchive := filepath.Join(filepath.Dir(archive), archiveName)
	if err := os.Rename(archive, namedArchive); err != nil {
		_ = os.Remove(archive)
		return result, err
	}
	archive = namedArchive
	defer os.Remove(archive)
	stat, err := os.Stat(archive)
	if err != nil {
		return result, err
	}
	archiveHash, err := fileSHA256(archive)
	if err != nil {
		return result, err
	}
	result = BackupRecord{BackupID: backupID, SnapshotID: m.ID, CreatedAt: time.Now().Unix(), Target: cfg.Target, Bytes: stat.Size(), SHA256: archiveHash, Files: len(index.Files)}
	switch cfg.Target {
	case "local":
		if err := os.MkdirAll(cfg.LocalDir, 0700); err != nil {
			return BackupRecord{}, err
		}
		name := filepath.Base(archive)
		dest := filepath.Join(cfg.LocalDir, name)
		if err := copyFileAtomic(archive, dest); err != nil {
			return BackupRecord{}, err
		}
		result.ArchivePath = dest
		result.Object = name
	case "s3":
		key := s3BackupKey(cfg.S3Prefix, m.ID, filepath.Base(archive))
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

func collectBackupSources(root string, m Manifest, includeMetadata bool) ([]backupSource, error) {
	seen := map[string]bool{}
	addFile := func(rel, role string) error {
		rel = filepath.ToSlash(rel)
		if !safeArchivePath(rel) || seen[rel] {
			return errors.New("invalid or duplicate backup path: " + rel)
		}
		p := filepath.Join(root, filepath.FromSlash(rel))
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
	if m.ID == "" || !strings.HasPrefix(m.ID, "mirror-") {
		return nil, errors.New("invalid snapshot id")
	}
	manifestRel := filepath.ToSlash(filepath.Join("manifests", m.ID+".json"))
	if err := addFile(manifestRel, "manifest"); err != nil {
		return nil, err
	}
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
		sources = append(sources, backupSource{ArchivePath: rel, Role: role, FilePath: filepath.Join(root, filepath.FromSlash(rel))})
	}
	if includeMetadata {
		for _, name := range []string{"settings.json", "currency.json", "sync-runs.json", "MODE", "SOURCE_IDENTITY", "bootstrap.json", "bootstrap-binding.json"} {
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
	p = filepath.ToSlash(p)
	return p != "" && p != "." && !strings.HasPrefix(p, "/") && path.Clean(p) == p && p != ".." && !strings.HasPrefix(p, "../") && !strings.ContainsRune(p, '\x00')
}

func sourceBytes(src backupSource) (int64, string, error) {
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
	h, err := fileSHA256(src.FilePath)
	return st.Size(), h, err
}

func createBackupArchive(ctx context.Context, cfg BackupConfig, backupID, snapshotID string, sources []backupSource) (string, BackupManifest, error) {
	var index BackupManifest
	index = BackupManifest{FormatVersion: backupManifestVersion, BackupID: backupID, SnapshotID: snapshotID, CreatedAt: time.Now().Unix(), Compression: "gzip"}
	for _, src := range sources {
		if err := ctx.Err(); err != nil {
			return "", index, err
		}
		size, hash, err := sourceBytes(src)
		if err != nil {
			return "", index, err
		}
		index.Files = append(index.Files, BackupFile{Path: src.ArchivePath, Role: src.Role, Size: size, SHA256: hash})
	}
	manifestBytes, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		return "", index, err
	}
	manifestBytes = append(manifestBytes, '\n')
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
	gz := gzip.NewWriter(f)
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
			err = writeTarFile(tw, src.ArchivePath, src.FilePath, index.Files)
		}
		if err != nil {
			_ = tw.Close()
			_ = gz.Close()
			_ = f.Close()
			return "", index, err
		}
	}
	if err = tw.Close(); err == nil {
		err = gz.Close()
	}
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

func writeTarFile(tw *tar.Writer, name, file string, entries []BackupFile) error {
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
	_, copyErr := io.Copy(tw, f)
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
			size, hash, e := sourceBytes(backupSource{FilePath: file})
			if e != nil || size != entry.Size || hash != entry.SHA256 {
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

func fileSHA256(name string) (string, error) {
	f, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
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
	u, err := url.Parse(cfg.S3Endpoint)
	if err != nil {
		return err
	}
	if cfg.S3PathStyle {
		u.Path = strings.TrimRight(u.Path, "/") + "/" + path.Join(cfg.S3Bucket, key)
	} else {
		u.Host = cfg.S3Bucket + "." + u.Host
		u.Path = strings.TrimRight(u.Path, "/") + "/" + key
	}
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
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("S3 upload failed with HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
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

// VerifyBackupArchive streams the gzip/tar and validates every listed file.
// It intentionally does not extract anything, so it is safe to run before restore.
func VerifyBackupArchive(name string) (BackupManifest, error) {
	f, err := os.Open(name)
	if err != nil {
		return BackupManifest{}, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return BackupManifest{}, err
	}
	defer gz.Close()
	tarReader := tar.NewReader(gz)
	header, err := tarReader.Next()
	if err != nil || header.Name != "backup-manifest.json" {
		return BackupManifest{}, errors.New("backup manifest must be the first archive entry")
	}
	manifestBytes, err := io.ReadAll(io.LimitReader(tarReader, 8*1024*1024))
	if err != nil {
		return BackupManifest{}, err
	}
	var manifest BackupManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return BackupManifest{}, err
	}
	if manifest.FormatVersion != backupManifestVersion || manifest.SnapshotID == "" || manifest.BackupID == "" {
		return BackupManifest{}, errors.New("unsupported or incomplete backup manifest")
	}
	expected := map[string]BackupFile{}
	for _, file := range manifest.Files {
		if !safeArchivePath(file.Path) || file.Size < 0 || len(file.SHA256) != 64 || expected[file.Path].Path != "" {
			return BackupManifest{}, errors.New("invalid backup file entry")
		}
		expected[file.Path] = file
	}
	seen := map[string]bool{}
	for {
		h, nextErr := tarReader.Next()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			return BackupManifest{}, nextErr
		}
		if !safeArchivePath(h.Name) || h.Typeflag != tar.TypeReg || h.Name == "backup-manifest.json" {
			return BackupManifest{}, errors.New("invalid backup archive entry")
		}
		entry, ok := expected[h.Name]
		if !ok || seen[h.Name] || h.Size != entry.Size {
			return BackupManifest{}, errors.New("unexpected or duplicate backup archive entry: " + h.Name)
		}
		hash := sha256.New()
		if _, err := io.Copy(hash, io.LimitReader(tarReader, h.Size)); err != nil {
			return BackupManifest{}, err
		}
		if hex.EncodeToString(hash.Sum(nil)) != entry.SHA256 {
			return BackupManifest{}, errors.New("backup checksum mismatch: " + h.Name)
		}
		seen[h.Name] = true
	}
	if len(seen) != len(expected) {
		return BackupManifest{}, errors.New("backup is missing referenced files")
	}
	return manifest, nil
}

// BackupCLI is deliberately separate from serve: it needs no Redis or PG and
// can be run from a maintenance container against a stopped or read-only data dir.
func BackupCLI(ctx context.Context, args []string, out io.Writer) error {
	if len(args) > 0 && args[0] == "verify" {
		fs := flag.NewFlagSet("backup verify", flag.ContinueOnError)
		archive := fs.String("archive", "", "archive path")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *archive == "" {
			return errors.New("backup verify requires --archive")
		}
		manifest, err := VerifyBackupArchive(*archive)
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
	store, err := NewStore(root, memory, 0)
	if err != nil {
		return err
	}
	record, err := store.Backup(ctx, cfg, *snapshotID)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(record)
}

