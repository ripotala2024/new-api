package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ManualTest 是一个「档位×模型」的人工智力测试结果。
//
// 与 Run 并列而非嵌套：它不参与机器评分，也不由调度器产生。
// TierID 的口径与 Run.TierID 一致——分组模式下是分组 id，否则是档位 id。
type ManualTest struct {
	TierID string
	Model  string

	// ImageName 是相对图片目录的文件名，不含目录。
	// 实际文件由 internal/manualimg 管理，这里只记名字。
	ImageName string
	ImageType string
	ImageSize int64

	Conclusion string
	// TestedOn 是人填的日历日期，YYYY-MM-DD。不是时间戳，没有时刻语义。
	TestedOn string
	// PublicVisible 为 false 时访客侧完全看不到这条（含图片端点）。
	PublicVisible bool

	// Score 是人工给的 0-100 分。ManualScoreUnset(-1) 表示没填。
	// 用哨兵而非 *int：读路径要落进非指针字段，指针会让每个消费点先判空。
	Score int

	CreatedAt int64
	UpdatedAt int64
}

// ManualScoreUnset 是「没填分数」的哨兵值，落在合法区间 [0,100] 之外。
//
// 导出是因为 httpapi 与模板层都要判断「填了没」，各写一个 -1 字面量
// 会让这个约定散在三处。
const ManualScoreUnset = -1

// manualTestColumns 是读路径共用的列顺序。
//
// 抽成常量而非在两处各写一遍：scanManualTest 按位置读，列顺序与它必须
// 严格对应，而两份各自维护的列表迟早会错开一列——那种错误不会报错，
// 只会让 conclusion 里出现日期。
const manualTestColumns = `tier_id, model, image_name, image_type, image_size,
	conclusion, tested_on, public_visible, manual_score, created_at, updated_at`

// UpsertManualTest 写入或更新一条，返回被这次写入替换掉的旧 ImageName。
// 无旧记录时返回空串；新旧同名时返回该名字（调用方据此判断不必删文件）。
//
// # 为什么取旧名与写入必须在同一事务内
//
// 两次并发上传同一组合时，「在事务外先查一次」拿到的旧名可能正是另一个
// 请求刚刚写进库的新名。调用方照它去删文件，删掉的就是库里正在引用的
// 那一个——结果是库里有记录、文件没了，而那正是我们要避免的不一致态。
func (s *Store) UpsertManualTest(ctx context.Context, m *ManualTest) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("开启人工实测写入事务: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var oldImageName string
	err = tx.QueryRowContext(ctx,
		`SELECT image_name FROM manual_tests WHERE tier_id = ? AND model = ?`,
		m.TierID, m.Model).Scan(&oldImageName)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("读取旧截图名: %w", err)
	}

	// created_at 刻意不出现在 DO UPDATE 里：它是「首次配置时间」，
	// 覆盖它会让 Settings 表格的「首次配置」与「最后更新」永远相等。
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO manual_tests
			(tier_id, model, image_name, image_type, image_size,
			 conclusion, tested_on, public_visible, manual_score,
			 created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(tier_id, model) DO UPDATE SET
			image_name     = excluded.image_name,
			image_type     = excluded.image_type,
			image_size     = excluded.image_size,
			conclusion     = excluded.conclusion,
			tested_on      = excluded.tested_on,
			public_visible = excluded.public_visible,
			manual_score   = excluded.manual_score,
			updated_at     = excluded.updated_at`,
		m.TierID, m.Model, m.ImageName, m.ImageType, m.ImageSize,
		m.Conclusion, m.TestedOn, boolToInt(m.PublicVisible), m.Score,
		m.CreatedAt, m.UpdatedAt); err != nil {
		return "", fmt.Errorf("写入人工实测记录: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("提交人工实测写入: %w", err)
	}
	return oldImageName, nil
}

// UpdateManualTestMeta 只改文本字段与开关，不动图片三件套。
//
// 对应「只改结论」与「只拨开关」两个用例。无记录时返回 sql.ErrNoRows——
// 静默无操作会让管理员以为改动已生效。
func (s *Store) UpdateManualTestMeta(ctx context.Context, tierID, model,
	conclusion, testedOn string, publicVisible bool, score int, updatedAt int64) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE manual_tests
		SET conclusion = ?, tested_on = ?, public_visible = ?,
		    manual_score = ?, updated_at = ?
		WHERE tier_id = ? AND model = ?`,
		conclusion, testedOn, boolToInt(publicVisible), score, updatedAt,
		tierID, model)
	if err != nil {
		return fmt.Errorf("更新人工实测元数据: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("读取更新行数: %w", err)
	}
	if affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// ManualTestByCombo 返回一个组合的人工实测记录。无记录返回 (nil, nil)。
//
// 不用 ErrNoRows 表达「没配过」：调用方每一处都要区分它与「查询出错」，
// 而没配过是绝对多数情况，让它走 error 分支会让每个调用点都先 errors.Is 一次。
func (s *Store) ManualTestByCombo(ctx context.Context, tierID, model string) (*ManualTest, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+manualTestColumns+` FROM manual_tests WHERE tier_id = ? AND model = ?`,
		tierID, model)

	m, err := scanManualTest(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("查询人工实测记录: %w", err)
	}
	return m, nil
}

// AllManualTests 返回全部记录，按最后更新倒序。
//
// 不分页：一个组合一行，而配过人工实测的组合是个位数到几十，
// 全量取回是一次查询，比让调用方处理分页简单得多。
func (s *Store) AllManualTests(ctx context.Context) ([]ManualTest, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+manualTestColumns+` FROM manual_tests ORDER BY updated_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("查询全部人工实测记录: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]ManualTest, 0)
	for rows.Next() {
		m, err := scanManualTest(rows)
		if err != nil {
			return nil, fmt.Errorf("读取人工实测记录: %w", err)
		}
		out = append(out, *m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历人工实测记录: %w", err)
	}
	return out, nil
}

// ManualTestImageNames 返回每条记录的「档位、模型、原图文件名」。
//
// 给缩略图补生成用（manualimg.BackfillSource）。只取这三列而不复用
// AllManualTests：补生成要在启动期跑，而结论字段可能很长——拉回整行
// 只为读一个文件名，在记录多起来之后是一笔没必要的内存开销。
func (s *Store) ManualTestImageNames(ctx context.Context) ([][3]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT tier_id, model, image_name FROM manual_tests`)
	if err != nil {
		return nil, fmt.Errorf("查询人工实测图片名: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([][3]string, 0)
	for rows.Next() {
		var tierID, model, imageName string
		if err := rows.Scan(&tierID, &model, &imageName); err != nil {
			return nil, fmt.Errorf("读取人工实测图片名: %w", err)
		}
		out = append(out, [3]string{tierID, model, imageName})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历人工实测图片名: %w", err)
	}
	return out, nil
}

// DeleteManualTest 删一条记录，返回它引用的图片名供调用方删文件。
// 幂等：无记录时返回 ("", nil)。
func (s *Store) DeleteManualTest(ctx context.Context, tierID, model string) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("开启人工实测删除事务: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var imageName string
	err = tx.QueryRowContext(ctx,
		`SELECT image_name FROM manual_tests WHERE tier_id = ? AND model = ?`,
		tierID, model).Scan(&imageName)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("读取待删截图名: %w", err)
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM manual_tests WHERE tier_id = ? AND model = ?`,
		tierID, model); err != nil {
		return "", fmt.Errorf("删除人工实测记录: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("提交人工实测删除: %w", err)
	}
	return imageName, nil
}

// rowScanner 让 scanManualTest 同时服务 QueryRow 与 Query 的遍历。
type rowScanner interface {
	Scan(dest ...any) error
}

func scanManualTest(sc rowScanner) (*ManualTest, error) {
	var m ManualTest
	var publicVisible int
	if err := sc.Scan(&m.TierID, &m.Model, &m.ImageName, &m.ImageType, &m.ImageSize,
		&m.Conclusion, &m.TestedOn, &publicVisible, &m.Score,
		&m.CreatedAt, &m.UpdatedAt); err != nil {
		return nil, err
	}
	m.PublicVisible = publicVisible != 0
	return &m, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
