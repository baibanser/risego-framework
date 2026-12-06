// Package instrument 给数据库连接加上执行观测：慢 SQL 告警与失败记录。
//
// 用法：
//
//	db, _ := pgx.Open(ctx, dsn)
//	mon := pgx.Open(...)
//	conn := instrument.Wrap(db, instrument.Options{
//	    SlowThreshold: 200 * time.Millisecond,
//	    Logger:        log.Default(),
//	})
//	// 之后所有查询都走 conn，超阈值时打一条 WARN
//
// 为什么用装饰器而不是改 pgx.Conn：Conn 接口只有 Query/Exec 两个方法，
// 装饰器能完整覆盖所有 SQL（包括 db.Query 内部的、ORM 生成的），
// 不必在每个执行点上散落计时代码。改驱动则要同时改 pgx 与将来的
// MySQL 实现，容易漏。
package instrument

import (
	"context"
	"strings"
	"time"

	"github.com/baibanser/risego-framework/log"
)

// Options 配置观测行为。
type Options struct {
	// SlowThreshold 是慢 SQL 阈值。<= 0 表示不检测慢查询。
	//
	// 建议值：Web 请求 100–300ms。低于 100ms 会在高负载下淹没日志，
	// 高于 500ms 则抓不到「让页面变慢但不至于超时」的那些查询。
	SlowThreshold time.Duration

	// Logger 是输出目标。nil 时用 log.Default()。
	Logger *log.Logger

	// LogSQL 控制是否在日志里附带完整 SQL。
	//
	// 默认（false）只记「表名 + 耗时 + 参数个数」——生产环境里 SQL
	// 常带用户数据（手机号、身份证），整条打出去等于把隐私写进日志。
	// 排查问题时临时打开。
	LogSQL bool

	// MaxSQLLen 是写入日志的 SQL 最大长度（默认 512）。
	// 批量 INSERT 的 SQL 可能有几十 KB，截断避免日志被单条撑爆。
	MaxSQLLen int
}

// Observer 是观测器：把执行耗时转成日志。
//
// 用法（驱动内部有钩子，不改变任何公开类型）：
//
//	conn, _ := pgx.Open(ctx, dsn)
//	conn.SetObserver(instrument.New(instrument.Options{
//	    SlowThreshold: 200 * time.Millisecond,
//	}).Observe)
//
// 为什么不做成「包装 Conn」：框架的 App.DB() 返回 *pgx.Conn，
// 调用方还要用 StartTrans 等驱动特有方法，包一层接口就把这些能力
// 弄丢了。钩子挂在驱动内部，既覆盖所有 SQL，又不破坏现有 API。
type Observer struct {
	opt Options
}

// Sink 是接收单条 SQL 事件的下游（例如 trace 面板的请求级收集器）。
//
// 通过 context 携带：谁想收 SQL，谁就把实现放进请求 ctx
// （trace.Middleware 已经这么做）。instrument 不依赖任何具体功能包——
// 依赖方向保持 db → 上层功能，而不是反过来。
type Sink interface {
	RecordSQL(sql string, d time.Duration, err error)
}

// sinkKey 是 Sink 在 context 里的键。私有类型保证只有 WithSink 能写入。
type sinkKey struct{}

// WithSink 把 SQL 事件接收方放进 ctx。
func WithSink(ctx context.Context, s Sink) context.Context {
	return context.WithValue(ctx, sinkKey{}, s)
}

// sinkFrom 取 ctx 里的 Sink；没有时返回 nil。
func sinkFrom(ctx context.Context) Sink {
	s, _ := ctx.Value(sinkKey{}).(Sink)
	return s
}

// New 创建观测器。
func New(opt Options) *Observer {
	if opt.Logger == nil {
		opt.Logger = log.Default()
	}
	if opt.MaxSQLLen <= 0 {
		opt.MaxSQLLen = 512
	}
	return &Observer{opt: opt}
}

// Observe 是钩子本体，签名与 pgx.Conn.SetObserver 一致。
//
// 优先级：转发给 ctx 里的 Sink（全量） > 失败记录 > 慢 SQL > 不记。
// 失败一定要记——否则「为什么这个请求 500 了」只能靠猜。
func (o *Observer) Observe(ctx context.Context, sql string, args []any, d time.Duration, err error) {
	// Sink 是全量转发（trace 面板要看到每一条，不只慢的），且不受
	// SlowThreshold=0 关闭慢日志的影响。
	if s := sinkFrom(ctx); s != nil {
		s.RecordSQL(sql, d, err)
	}

	kind := kindOf(sql)

	if err != nil {
		o.logError(ctx, kind, sql, args, d, err)
		return
	}
	if o.opt.SlowThreshold > 0 && d >= o.opt.SlowThreshold {
		o.logSlow(ctx, kind, sql, args, d)
	}
}

func (o *Observer) logSlow(ctx context.Context, kind, sql string, args []any, d time.Duration) {
	kv := []any{
		"kind", kind,
		"duration", d.String(),
		"threshold", o.opt.SlowThreshold.String(),
		"table", tableOf(sql),
		"args", len(args),
	}
	kv = o.appendSQL(kv, sql)
	kv = appendContext(kv, ctx)

	o.opt.Logger.Warn("slow sql", kv...)
}

func (o *Observer) logError(ctx context.Context, kind, sql string, args []any, d time.Duration, err error) {
	kv := []any{
		"kind", kind,
		"duration", d.String(),
		"table", tableOf(sql),
		"args", len(args),
		"error", err.Error(),
	}
	kv = o.appendSQL(kv, sql)
	kv = appendContext(kv, ctx)

	o.opt.Logger.Error("sql failed", kv...)
}

// appendSQL 按配置决定是否附上 SQL，并截断。
func (o *Observer) appendSQL(kv []any, sql string) []any {
	if !o.opt.LogSQL {
		return kv
	}
	if len(sql) > o.opt.MaxSQLLen {
		sql = sql[:o.opt.MaxSQLLen] + "…(truncated)"
	}
	return append(kv, "sql", sql)
}

// kindOf 从 SQL 首词推断是查询还是写入，用于日志分类。
func kindOf(sql string) string {
	s := strings.TrimSpace(sql)
	if len(s) >= 6 && strings.EqualFold(s[:6], "SELECT") {
		return "query"
	}
	return "exec"
}

// appendContext 把请求标识带进日志，便于把慢 SQL 关联到具体请求。
//
// 只取约定的两个键，不做全量遍历——context 里可能有很多值，
// 全打出来既吵又有泄漏风险。
func appendContext(kv []any, ctx context.Context) []any {
	if ctx == nil {
		return kv
	}
	if v := ctx.Value(traceIDKey{}); v != nil {
		kv = append(kv, "trace_id", v)
	}
	if v := ctx.Value(pathKey{}); v != nil {
		kv = append(kv, "path", v)
	}
	return kv
}

// traceIDKey / pathKey 是 context 里用于日志关联的键。
//
// 导出成函数是因为键类型必须私有（否则别的包能用同类型覆盖），
// 但写入方需要能构造——用函数而不是导出变量，避免被误改。
type traceIDKey struct{}
type pathKey struct{}

// WithTraceID 把请求标识放进 context，慢 SQL 日志会自动带上它。
func WithTraceID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, traceIDKey{}, id)
}

// WithPath 把请求路径放进 context，慢 SQL 日志会自动带上它。
func WithPath(ctx context.Context, path string) context.Context {
	return context.WithValue(ctx, pathKey{}, path)
}

// tableOf 从 SQL 里粗取出主表名，用于日志聚合。
//
// 精确解析 SQL 需要完整语法分析，收益不抵成本；这里只处理
// 最常见的两种形态（SELECT ... FROM x / INSERT INTO x / UPDATE x），
// 取不到就返回空串——日志里缺一个字段，好过猜错一个。
func tableOf(sql string) string {
	s := strings.TrimSpace(sql)
	upper := strings.ToUpper(s)

	var rest string
	switch {
	case strings.HasPrefix(upper, "SELECT"):
		i := strings.Index(upper, " FROM ")
		if i < 0 {
			return ""
		}
		rest = s[i+6:]
	case strings.HasPrefix(upper, "INSERT INTO"):
		rest = s[len("INSERT INTO"):]
	case strings.HasPrefix(upper, "UPDATE"):
		rest = s[len("UPDATE"):]
	case strings.HasPrefix(upper, "DELETE FROM"):
		rest = s[len("DELETE FROM"):]
	default:
		return ""
	}

	return firstIdent(rest)
}

// firstIdent 取出开头的标识符（可能带引号）。
func firstIdent(s string) string {
	s = strings.TrimLeft(s, " \t\n\r")

	if s == "" {
		return ""
	}

	// 带引号："tbl" / `tbl` / [tbl]
	if q := s[0]; q == '"' || q == '`' || q == '[' {
		closing := byte('"')
		switch q {
		case '`':
			closing = '`'
		case '[':
			closing = ']'
		}
		if end := strings.IndexByte(s[1:], closing); end >= 0 {
			return s[1 : 1+end]
		}
		return ""
	}

	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '(' || c == ';' {
			return s[:i]
		}
	}
	return s
}
