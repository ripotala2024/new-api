package mirror

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestBackupConfigRejectsUnsafePrefix(t *testing.T) {
	cfg := BackupConfig{Target: "s3", S3Endpoint: "https://minio.example", S3Bucket: "bucket", S3Prefix: "../escape", S3Region: "us-east-1", S3AccessKey: "access", S3SecretKey: "secret"}
	if err := cfg.Validate(); err == nil {
		t.Fatal("unsafe S3 prefix accepted")
	}
}

func TestBackupArchiveRoundTrip(t *testing.T) {
	root := t.TempDir()
	dataPath := filepath.Join(root, "rows.parquet")
	if err := os.WriteFile(dataPath, []byte("immutable fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	staging := filepath.Join(root, "staging")
	sources := []backupSource{
		{ArchivePath: "CURRENT", Role: "current", Data: []byte("mirror-0000000000000000001\n")},
		{ArchivePath: "immutable/common/2026-11-27/rows.parquet", Role: "snapshot", FilePath: dataPath},
	}
	archive, index, err := createBackupArchive(context.Background(), BackupConfig{Target: "s3", StagingDir: staging}, "backup-test", "mirror-0000000000000000001", sources)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(archive)
	if len(index.Files) != 2 {
		t.Fatalf("files = %d, want 2", len(index.Files))
	}
	verified, err := VerifyBackupArchive(archive)
	if err != nil {
		t.Fatal(err)
	}
	if verified.SnapshotID != "mirror-0000000000000000001" || len(verified.Files) != 2 {
		t.Fatalf("verified manifest = %+v", verified)
	}
}
