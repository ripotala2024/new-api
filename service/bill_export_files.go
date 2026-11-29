package service

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

const (
	billPartRows = 500000
	billPartSize = 128 << 20
)

type BillExportFile struct {
	ID           string `json:"id"`
	Kind         string `json:"kind"`
	Name         string `json:"name"`
	Date         string `json:"date,omitempty"`
	Part         int    `json:"part,omitempty"`
	Rows         int64  `json:"rows,omitempty"`
	ConsumeQuota string `json:"consume_quota,omitempty"`
	RefundQuota  string `json:"refund_quota,omitempty"`
	Bytes        int64  `json:"bytes"`
	SHA256       string `json:"sha256"`
	ExpiresAt    int64  `json:"expires_at"`
}

type billDiskBudget struct{ limit, used int64 }

func (b *billDiskBudget) reserve(n int64) error {
	if n < 0 || n > b.limit-b.used {
		return errBillDiskBudget
	}
	b.used += n
	return nil
}

type billStagedFile struct {
	root   *os.Root
	name   string
	file   *os.File
	digest hash.Hash
	budget *billDiskBudget
	size   int64
}

func openBillStagedFile(root *os.Root, name string, budget *billDiskBudget) (*billStagedFile, error) {
	file, err := root.OpenFile(name+".tmp", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	return &billStagedFile{root: root, name: name, file: file, digest: sha256.New(), budget: budget}, nil
}

func (f *billStagedFile) Write(p []byte) (int, error) {
	if err := f.budget.reserve(int64(len(p))); err != nil {
		return 0, err
	}
	n, err := f.file.Write(p)
	f.size += int64(n)
	_, _ = f.digest.Write(p[:n])
	return n, err
}

func (f *billStagedFile) finish() (BillExportFile, error) {
	flushErr := f.file.Sync()
	closeErr := f.file.Close()
	f.file = nil
	if err := errors.Join(flushErr, closeErr); err != nil {
		return BillExportFile{}, err
	}
	if err := f.root.Rename(f.name+".tmp", f.name); err != nil {
		return BillExportFile{}, err
	}
	return BillExportFile{Name: filepath.Base(f.name), Bytes: f.size, SHA256: hex.EncodeToString(f.digest.Sum(nil))}, nil
}

func (f *billStagedFile) discard() {
	if f.file != nil {
		_ = f.file.Close()
	}
	_ = f.root.Remove(f.name + ".tmp")
}

func writeBillFile(root *os.Root, name string, budget *billDiskBudget, write func(io.Writer) error) (BillExportFile, error) {
	file, err := openBillStagedFile(root, name, budget)
	if err != nil {
		return BillExportFile{}, err
	}
	defer file.discard()
	if err := write(file); err != nil {
		return BillExportFile{}, err
	}
	return file.finish()
}

type billDetailWriter struct {
	root                *os.Root
	dir, date           string
	expiresAt           int64
	budget              *billDiskBudget
	partLimit, rowLimit int64
	files               []BillExportFile
	part                *billStagedFile
	buffer              *bufio.Writer
	counts              billCounts
	line                bytes.Buffer
}

func (d *billDetailWriter) write(row billSnapshotRow, money billMoney, counts billCounts) error {
	values := LogExportRow(&row.Log, row.Aux, time.Unix(row.Log.CreatedAt, 0).In(billLocation).Format(time.DateTime), money.amount(int64(row.Log.Quota)), money.displayUSD)
	for i := range values {
		values[i] = safeBillCSVCell(values[i])
	}
	values = append(values, strconv.Itoa(row.Log.Quota))
	d.line.Reset()
	writer := csv.NewWriter(&d.line)
	if err := writer.Write(values); err != nil {
		return err
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return err
	}
	if d.part != nil && (d.counts[billRows] >= d.rowLimit || d.part.size+int64(d.buffer.Buffered()+d.line.Len()) > d.partLimit) {
		if err := d.finishPart(); err != nil {
			return err
		}
	}
	if d.part == nil {
		name := fmt.Sprintf("%s-part-%03d.csv", d.date, len(d.files)+1)
		part, err := openBillStagedFile(d.root, filepath.Join(d.dir, name), d.budget)
		if err != nil {
			return err
		}
		d.part = part
		d.buffer = bufio.NewWriterSize(part, 64<<10)
		if _, err := d.buffer.WriteString("\xef\xbb\xbf"); err != nil {
			return err
		}
		header := csv.NewWriter(d.buffer)
		if err := header.Write(append(LogExportHeader(), "原始 quota")); err != nil {
			return err
		}
		header.Flush()
		if err := header.Error(); err != nil {
			return err
		}
	}
	if d.part.size+int64(d.buffer.Buffered()+d.line.Len()) > d.partLimit {
		return errBillDiskBudget
	}
	if _, err := d.buffer.Write(d.line.Bytes()); err != nil {
		return err
	}
	return d.counts.add(counts)
}

func (d *billDetailWriter) finishPart() error {
	if d.part == nil {
		return nil
	}
	if err := d.buffer.Flush(); err != nil {
		return err
	}
	file, err := d.part.finish()
	if err != nil {
		return err
	}
	file.Part, file.Date, file.Kind = len(d.files)+1, d.date, "detail"
	file.ID = fmt.Sprintf("detail-%s-%03d", file.Date, file.Part)
	file.Rows, file.ExpiresAt = d.counts[billRows], d.expiresAt
	file.ConsumeQuota = strconv.FormatInt(d.counts[billConsume], 10)
	file.RefundQuota = strconv.FormatInt(d.counts[billRefund], 10)
	d.files = append(d.files, file)
	d.part, d.buffer, d.counts = nil, nil, billCounts{}
	return nil
}

func safeBillCSVCell(value string) string {
	trimmed := strings.TrimLeftFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) })
	if strings.HasPrefix(value, "\t") || strings.HasPrefix(value, "\r") || strings.HasPrefix(value, "\n") ||
		(trimmed != "" && strings.ContainsRune("=+-@＝＋－＠", []rune(trimmed)[0])) {
		return "'" + value
	}
	return value
}

func generateBillFiles(ctx context.Context, root *os.Root, base, snapshotDir, dir string, budget *billDiskBudget, bill *model.BillExport, condition billCondition, snapshot billSnapshot, expiresAt int64, progress *billProgress) ([]BillExportFile, error) {
	progress.step = "create_aggregation_directory"
	work := filepath.Join(dir, ".work")
	if err := root.Mkdir(work, 0700); err != nil {
		return nil, err
	}
	defer root.RemoveAll(work)
	progress.step = "open_aggregation"
	agg, err := openBillAggregation(ctx, filepath.Join(base, work, "summary.db"), budget)
	if err != nil {
		return nil, err
	}
	defer agg.close()
	var total billCounts
	details := make([]BillExportFile, 0, len(snapshot.Days))
	for _, day := range snapshot.Days {
		progress.step = "generate_daily_csv"
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		progress.CurrentDate = day.Date
		if err := progress.update(true); err != nil {
			return nil, err
		}
		detail := billDetailWriter{root: root, dir: dir, date: day.Date, expiresAt: expiresAt, budget: budget, partLimit: billPartSize, rowLimit: billPartRows}
		if err := generateBillDay(ctx, filepath.Join(snapshotDir, day.Date+".jsonl"), condition, day, &detail, agg, &total, progress); err != nil {
			return nil, fmt.Errorf("生成 %s 明细: %w", day.Date, err)
		}
		details = append(details, detail.files...)
		progress.DaysCompleted++
	}
	progress.step = "flush_aggregation"
	if err := agg.flush(ctx); err != nil {
		return nil, err
	}
	progress.step = "validate_detail_rows"
	var detailRows int64
	for _, f := range details {
		detailRows += f.Rows
	}
	if detailRows != total[billRows] {
		return nil, errBillAmountInvalid
	}
	progress.Phase, progress.CurrentDate = "validating", ""
	if err := progress.update(true); err != nil {
		return nil, err
	}
	progress.step = "write_summary_xlsx"
	summary, err := writeBillSummary(ctx, root, filepath.Join(dir, "汇总.xlsx"), filepath.Join(base, work), budget, condition.Money, agg, total)
	if err != nil {
		return nil, err
	}
	summary.ID, summary.Kind, summary.ExpiresAt = "summary", "summary", expiresAt
	files := append([]BillExportFile{summary}, details...)
	progress.step = "write_readme"
	readme, err := writeBillFile(root, filepath.Join(dir, "说明.txt"), budget, func(w io.Writer) error {
		_, err := fmt.Fprintf(w, "消费日志快照对账单 %s（v%d）\n账期（北京时间，含首尾自然日）：%s 至 %s\n快照时间：%s\n未结账期：%t\n日志覆盖：%s\n\n以历史整数 quota 为准，净消费 = 消费 − 退款。\n这是日志快照，不是资金总账或最终关账单；快照之后的补账需重新生成。\nCSV 保留旧表头并追加原始 quota。请将长数字标识按文本导入。\n四张汇总表是同一笔账的不同视图，不可再相加。\n空日期请见 manifest.json，不生成空 CSV。\n", bill.ID, bill.Version, condition.StartDate, condition.EndDate, time.Unix(snapshot.TakenAt, 0).In(billLocation).Format(time.DateTime), condition.OpenPeriod, condition.coverageNote())
		return err
	})
	if err != nil {
		return nil, err
	}
	readme.ID, readme.Kind, readme.ExpiresAt = "readme", "readme", expiresAt
	files = append(files, readme)
	progress.step = "encode_manifest"
	manifestBody, err := common.Marshal(struct {
		BillID           string            `json:"bill_id"`
		Version          int               `json:"version"`
		Format           int               `json:"format"`
		Period           BillExportRequest `json:"period"`
		Timezone         string            `json:"timezone"`
		Source           string            `json:"source"`
		SnapshotAt       int64             `json:"snapshot_at"`
		OpenPeriod       bool              `json:"open_period"`
		IncompleteBefore int64             `json:"incomplete_before,omitempty"`
		Money            billMoney         `json:"money"`
		Days             []billSnapshotDay `json:"days"`
		Totals           map[string]string `json:"totals"`
		Files            []BillExportFile  `json:"files"`
	}{
		BillID: bill.ID, Version: bill.Version, Format: condition.Format, Period: condition.BillExportRequest,
		Timezone: billLocation.String(), Source: condition.Source, SnapshotAt: snapshot.TakenAt, OpenPeriod: condition.OpenPeriod, IncompleteBefore: condition.incompleteBefore(), Money: condition.Money,
		Days: snapshot.Days, Totals: map[string]string{"consume_quota": strconv.FormatInt(total[billConsume], 10), "refund_quota": strconv.FormatInt(total[billRefund], 10),
			"net_quota": strconv.FormatInt(total[billConsume]-total[billRefund], 10), "rows": strconv.FormatInt(total[billRows], 10)}, Files: files,
	})
	if err != nil {
		return nil, err
	}
	progress.step = "write_manifest"
	manifest, err := writeBillFile(root, filepath.Join(dir, "manifest.json"), budget, func(w io.Writer) error {
		_, err := w.Write(manifestBody)
		return err
	})
	if err != nil {
		return nil, err
	}
	manifest.ID, manifest.Kind, manifest.ExpiresAt = "manifest", "manifest", expiresAt
	files = append(files, manifest)
	progress.Phase = "packaging"
	if err := progress.update(true); err != nil {
		return nil, err
	}
	progress.step = "write_zip"
	archive, err := writeBillFile(root, filepath.Join(dir, "bill.zip"), budget, func(w io.Writer) error {
		zw := zip.NewWriter(w)
		for _, f := range files {
			method := uint16(zip.Deflate)
			if f.Kind == "summary" {
				method = zip.Store
			}
			entry, err := zw.CreateHeader(&zip.FileHeader{Name: f.Name, Method: method})
			if err != nil {
				return err
			}
			source, err := root.Open(filepath.Join(dir, f.Name))
			if err != nil {
				return err
			}
			digest := sha256.New()
			n, copyErr := io.Copy(io.MultiWriter(entry, digest), billContextReader{ctx: ctx, r: source})
			if err := errors.Join(copyErr, source.Close()); err != nil {
				return err
			}
			if n != f.Bytes || hex.EncodeToString(digest.Sum(nil)) != f.SHA256 {
				return errors.New("账单成品校验失败")
			}
		}
		return zw.Close()
	})
	if err != nil {
		return nil, err
	}
	archive.ID, archive.Kind, archive.ExpiresAt = "archive", "archive", expiresAt
	return append(files, archive), nil
}

type billContextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r billContextReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(b)
}

func generateBillDay(ctx context.Context, source string, condition billCondition, day billSnapshotDay, detail *billDetailWriter, agg *billAggregation, total *billCounts, progress *billProgress) error {
	defer func() {
		if detail.part != nil {
			detail.part.discard()
		}
	}()
	input, err := detail.root.Open(source)
	if err != nil {
		return ErrBillSnapshotInvalid
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != day.Bytes {
		return ErrBillSnapshotInvalid
	}
	digest := sha256.New()
	scanner := bufio.NewScanner(io.TeeReader(billContextReader{ctx: ctx, r: input}, digest))
	scanner.Buffer(make([]byte, 64<<10), billSnapshotRowSize)
	dayStart, err := time.ParseInLocation(time.DateOnly, day.Date, billLocation)
	if err != nil {
		return ErrBillSnapshotInvalid
	}
	var rows, cursorAt int64
	var cursorID int
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		var row billSnapshotRow
		if err := common.Unmarshal(scanner.Bytes(), &row); err != nil {
			return ErrBillSnapshotInvalid
		}
		log := row.Log
		if (len(condition.Sites) != 0 && (log.SourceId != 0 || !slices.Contains(condition.Sites, log.Site))) || log.Id <= 0 ||
			log.CreatedAt < dayStart.Unix() || log.CreatedAt >= dayStart.AddDate(0, 0, 1).Unix() ||
			log.CreatedAt < cursorAt || (log.CreatedAt == cursorAt && log.Id <= cursorID) ||
			(condition.UserID != 0 && log.UserId != condition.UserID) || (condition.TokenID != 0 && log.TokenId != condition.TokenID) ||
			(condition.Group != "" && log.Group != condition.Group) {
			return ErrBillSnapshotInvalid
		}
		cursorAt, cursorID = log.CreatedAt, log.Id
		counts, err := billRowCounts(row)
		if err != nil {
			return err
		}
		if err := total.add(counts); err != nil {
			return err
		}
		if err := agg.add(ctx, row, counts); err != nil {
			return err
		}
		if err := detail.write(row, condition.Money, counts); err != nil {
			return err
		}
		rows++
		progress.RowsProcessed++
		if err := progress.update(false); err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: %v", ErrBillSnapshotInvalid, err)
	}
	if rows != day.Rows || hex.EncodeToString(digest.Sum(nil)) != day.SHA256 {
		return ErrBillSnapshotInvalid
	}
	return detail.finishPart()
}
