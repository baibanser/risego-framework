// Package pgx 是 db.Conn 的 PostgreSQL 实现（驱动层）。
//
// 只做协议适配，不含 SQL 生成：SQL 由 db.Query 负责，本包负责连接、参数、
// 结果集与事务。
//
//	conn, err := pgx.Open(ctx, pgx.DSN("127.0.0.1", 5432, "app", "root", "root"))
//	defer conn.Close()
//	m := orm.Of[User](conn)
package pgx

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	pgxlib "github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/baibanser/risego-framework/db"
)

// ErrNoLastInsertID 表示 PostgreSQL 不支持 LastInsertID：
// 需要用 INSERT ... RETURNING 取回自增值（本框架默认就是这样做的）。
var ErrNoLastInsertID = errors.New("pgx: LastInsertID is not supported by PostgreSQL, use RETURNING")

// Options 是连接池参数。
type Options struct {
	MaxConns          int32
	MinConns          int32
	MaxConnLifetime   time.Duration
	MaxConnIdleTime   time.Duration
	HealthCheckPeriod time.Duration
	// SearchPath 设置 schema，默认 public。
	SearchPath string
}

// Conn 是 pgx 连接池的包装，实现 db.Conn。
type Conn struct {
	pool *pgxpool.Pool

	// observe 是可选执行观测钩子（慢 SQL 告警、失败记录）。
	// nil 表示不观测。放在驱动内部而不是包一层：DB() 返回 *Conn，
	// 外部还需要 StartTrans 等驱动特有方法，包一层就取不到了。
	observe func(ctx context.Context, sql string, args []any, d time.Duration, err error)
}

// SetObserver 设置执行观测钩子。
//
// 钩子在每次 Query/Exec 之后调用，参数是原始 SQL、参数、耗时与错误。
// 它是「只读回调」，不能影响执行结果——返回值被忽略，
// 钩子内部 panic 会被捕获并丢弃，避免观测代码拖垮业务查询。
func (c *Conn) SetObserver(fn func(ctx context.Context, sql string, args []any, d time.Duration, err error)) {
	c.observe = fn
}

// fireObserve 安全地调用观测钩子。
func (c *Conn) fireObserve(ctx context.Context, sql string, args []any, d time.Duration, err error) {
	if c.observe == nil {
		return
	}
	// 观测失败不能影响查询：panic 就地吞掉。
	// 这里用 recover 而不是让调用方保证——观测代码常在半夜加，
	// 一个 nil map 写就足以让整个服务 500。
	defer func() { _ = recover() }()
	c.observe(ctx, sql, args, d, err)
}

var _ db.Conn = (*Conn)(nil)

// DSN 由分散的连接参数拼出连接串。
//
// sslmode 可选（变参，向后兼容）：缺省 disable 保持既有行为，
// 生产环境跨网段连接强烈建议 require / verify-full：
//
//	pgx.DSN(h, p, db, u, pw, "require")
func DSN(host string, port int, database, user, password string, sslmode ...string) string {
	mode := "disable"
	if len(sslmode) > 0 && sslmode[0] != "" {
		mode = sslmode[0]
	}
	q := url.Values{}
	q.Set("sslmode", mode)
	if port <= 0 {
		port = 5432
	}
	return fmt.Sprintf("postgres://%s:%s@%s:%d/%s?%s",
		url.QueryEscape(user), url.QueryEscape(password), host, port, database, q.Encode())
}

// Open 建立连接池并做一次连通性探测（快速失败优于运行期才发现连不上）。
func Open(ctx context.Context, dsn string, opts ...Options) (*Conn, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("pgx: parse dsn: %w", err)
	}
	if len(opts) > 0 {
		o := opts[0]
		if o.MaxConns > 0 {
			cfg.MaxConns = o.MaxConns
		}
		if o.MinConns > 0 {
			cfg.MinConns = o.MinConns
		}
		if o.MaxConnLifetime > 0 {
			cfg.MaxConnLifetime = o.MaxConnLifetime
		}
		if o.MaxConnIdleTime > 0 {
			cfg.MaxConnIdleTime = o.MaxConnIdleTime
		}
		if o.HealthCheckPeriod > 0 {
			cfg.HealthCheckPeriod = o.HealthCheckPeriod
		}
		if o.SearchPath != "" {
			cfg.ConnConfig.RuntimeParams["search_path"] = o.SearchPath
		}
	}

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("pgx: create pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("pgx: ping: %w", err)
	}
	return &Conn{pool: pool}, nil
}

// Grammar 返回该驱动使用的方言（PostgreSQL）。
func (c *Conn) Grammar() db.Grammar { return db.DefaultGrammar }

// Close 关闭连接池。
func (c *Conn) Close() {
	c.pool.Close()
}

// Pool 暴露底层连接池，供需要 pgx 原生能力的场景（COPY、LISTEN 等）使用。
func (c *Conn) Pool() *pgxpool.Pool { return c.pool }

// Query 执行查询并返回结果集。
func (c *Conn) Query(ctx context.Context, sql string, args ...any) (db.Rows, error) {
	start := time.Now()
	rows, err := c.pool.Query(ctx, sql, args...)
	if err != nil {
		err = wrapError(err)
		c.fireObserve(ctx, sql, args, time.Since(start), err)
		return nil, err
	}
	c.fireObserve(ctx, sql, args, time.Since(start), nil)
	return newRows(rows), nil
}

// Exec 执行写入语句。
func (c *Conn) Exec(ctx context.Context, sql string, args ...any) (db.Result, error) {
	start := time.Now()
	tag, err := c.pool.Exec(ctx, sql, args...)
	if err != nil {
		err = wrapError(err)
		c.fireObserve(ctx, sql, args, time.Since(start), err)
		return nil, err
	}
	c.fireObserve(ctx, sql, args, time.Since(start), nil)
	return result{tag: tag}, nil
}

// StartTrans 开启事务（对应 ThinkPHP 的 startTrans）。
func (c *Conn) StartTrans(ctx context.Context) (*Tx, error) {
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return nil, wrapError(err)
	}
	// 观测钩子随事务传递：事务内恰恰是最该盯住慢 SQL 的地方
	//（长事务持锁），漏观测等于监控盲区。
	return &Tx{tx: tx, observe: c.observe}, nil
}

// Transaction 在事务中执行 fn：返回 nil 提交，返回 error（或 panic）回滚。
//
//	err := conn.Transaction(ctx, func(tx *pgx.Tx) error {
//	    _, err := orm.Of[User](tx).Create(&u)
//	    return err
//	})
func (c *Conn) Transaction(ctx context.Context, fn func(tx *Tx) error) (err error) {
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return wrapError(err)
	}

	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(ctx)
		}
	}()

	if err := fn(&Tx{tx: tx, observe: c.observe}); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return wrapError(err)
	}
	committed = true
	return nil
}

// rows 适配 pgx.Rows 到 db.Rows。
type rows struct {
	pgxlib.Rows
	cols []string
}

func newRows(r pgxlib.Rows) *rows {
	fields := r.FieldDescriptions()
	cols := make([]string, len(fields))
	for i, f := range fields {
		cols[i] = f.Name
	}
	return &rows{Rows: r, cols: cols}
}

// Columns 返回列名。
func (r *rows) Columns() []string { return r.cols }

// Scan 直接透传给 pgx。
func (r *rows) Scan(dest ...any) error {
	if err := r.Rows.Scan(dest...); err != nil {
		return err
	}

	// pgx 会把 NUMERIC 扫成 pgtype.Numeric，上层（orm 的 toFloat64、模板）认不出来，
	// 结果是价格显示 0 且不报错。驱动层负责归一化成基础类型——
	// 这是「适配层」该干的事，换 MySQL 驱动时上层代码不用改。
	for _, d := range dest {
		if p, ok := d.(*any); ok {
			*p = normalizeValue(*p)
		}
	}
	return nil
}

// normalizeValue 把 pgx 特有的包装类型降级成 Go 基础类型。
func normalizeValue(v any) any {
	switch x := v.(type) {
	case pgtype.Numeric:
		return numericToFloat(x)
	case *pgtype.Numeric:
		if x == nil {
			return nil
		}
		return numericToFloat(*x)
	}
	return v
}

// numericToFloat 把 NUMERIC 转成 float64，转换失败或 NULL 时返回 nil。
//
// 注意精度：NUMERIC 能表示比 float64 更大的数与更多小数位。
// 金额场景建议存整数分，或读成 string 自行处理（本框架选 float64 是为了易用）。
func numericToFloat(n pgtype.Numeric) any {
	if !n.Valid {
		return nil
	}
	f, err := n.Float64Value()
	if err != nil || !f.Valid {
		return nil
	}
	return f.Float64
}

// Close 关闭结果集。pgx 的 Close 没有返回值，这里统一成 error 以匹配 db.Rows。
func (r *rows) Close() error {
	r.Rows.Close()
	return nil
}

type result struct {
	tag pgconn.CommandTag
}

func (r result) RowsAffected() int64 { return r.tag.RowsAffected() }

func (r result) LastInsertID() (int64, error) { return 0, ErrNoLastInsertID }

// wrapError 补充可读的上下文，保留原始错误链。
func wrapError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return fmt.Errorf("pgx: %s (code=%s, table=%s): %w", pgErr.Message, pgErr.Code, pgErr.TableName, err)
	}
	return err
}
