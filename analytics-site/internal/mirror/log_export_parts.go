package mirror

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
)

// writePartitionedCSV preserves the single CSV format for small exports.
// Only the first part is spooled separately; once a second part is needed,
// subsequent parts stream directly into the ZIP. No full result is buffered.
func writePartitionedCSV(ctx context.Context, dst io.Writer, dir string, header []string, maxRows int, maxBytes int64, guard func() error, produce func(func([]string) error) error) (bool, error) {
	if maxRows <= 0 || maxBytes <= 0 {
		return false, errors.New("invalid CSV part limits")
	}
	check := func() error {
		if err := ctx.Err(); err != nil { return err }
		if guard != nil { return guard() }
		return nil
	}
	if err := check(); err != nil { return false, err }
	first, err := os.CreateTemp(dir, "log-export-part-*")
	if err != nil { return false, err }
	defer os.Remove(first.Name())
	defer first.Close()

	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	encode := func(row []string) ([]byte, error) {
		buf.Reset()
		if err := cw.Write(row); err != nil { return nil, err }
		cw.Flush()
		return buf.Bytes(), cw.Error()
	}
	headerBytes, err := encode(header)
	if err != nil { return false, err }
	prefix := append([]byte{0xef, 0xbb, 0xbf}, headerBytes...)
	if int64(len(prefix)) > maxBytes { return false, errors.New("CSV header exceeds part limit") }

	var zw *zip.Writer
	var part io.Writer = first
	partNumber, partRows := 1, 0
	partBytes := int64(0)
	write := func(data []byte) error {
		n, err := part.Write(data)
		partBytes += int64(n)
		if err == nil && n != len(data) { return io.ErrShortWrite }
		return err
	}
	if err := write(prefix); err != nil { return false, err }
	entryName := func(n int) string { return fmt.Sprintf("analytics-logs-%03d.csv", n) }
	rotate := func() error {
		if err := check(); err != nil { return err }
		if zw == nil {
			zw = zip.NewWriter(dst)
			entry, err := zw.Create(entryName(1))
			if err != nil { return err }
			if _, err = first.Seek(0, io.SeekStart); err != nil { return err }
			if _, err = io.Copy(entry, first); err != nil { return err }
			if err = first.Close(); err != nil { return err }
			_ = os.Remove(first.Name())
		}
		partNumber++
		entry, err := zw.Create(entryName(partNumber))
		if err != nil { return err }
		part, partRows, partBytes = entry, 0, 0
		return write(prefix)
	}
	if err := produce(func(row []string) error {
		if err := ctx.Err(); err != nil { return err }
		data, err := encode(row)
		if err != nil { return err }
		size := int64(len(data))
		if size > maxBytes-int64(len(prefix)) {
			return errors.New("single CSV record exceeds part byte limit")
		}
		if partRows >= maxRows || size > maxBytes-partBytes {
			if err := rotate(); err != nil { return err }
		}
		if err := write(data); err != nil { return err }
		partRows++
		return nil
	}); err != nil { return false, err }
	if err := ctx.Err(); err != nil { return false, err }
	if zw != nil { return true, zw.Close() }
	if _, err := first.Seek(0, io.SeekStart); err != nil { return false, err }
	_, err = io.Copy(dst, first)
	return false, err
}
