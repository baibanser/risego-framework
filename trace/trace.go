// Package trace 是开发期的请求追踪面板（对应 ThinkPHP 的页面 Trace）。
//
// 只在 debug 模式启用，把「这次请求的时间花在哪」以浮层形式追加到 HTML 页面底部：
//
//	app.Use(trace.Middleware(trace.Options{
//	    Enabled: app.IsDebug(),
//	}))
//
// 面板包含：总耗时、路由、SQL 列表（含耗时与次数）、以及各阶段耗时。
// 它和慢 SQL 告警是配套的：慢 SQL 告诉你哪条语句慢，
// 面板告诉你「这个页面为什么慢」——慢在 SQL、模板渲染，还是纯计算。
//
// 为什么不直接抄 TP 的 Trace：TP 把 trace 当全局数组收集，靠 Debug 类
// 到处 static::remark()。Go 里用 request-scoped 的 Collector 更合适——
// 并发请求之间不会串数据，每个请求一个实例，用完即弃。
package trace

import (
	"bytes"
	"context"
	"fmt"
	"html"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/config"
	"github.com/baibanser/risego-framework/db/instrument"
)

// 启用框架约定：应用 blank import 本包后，Boot 检测到 app.trace=true
// （且 debug 模式）会自动挂载面板——业务代码不再需要手工 app.Use。
//
// database.log_sql 同时驱动两处「SQL 原文」：日志附全文、面板显示原文。
// 一个键管一个语义（开发期要不要暴露 SQL 明细），不另造配置。
func init() {
	rise.RegisterTraceFactory(func(cfg *config.Config) rise.Middleware {
		return Middleware(Options{
			Enabled: true,
			LogSQL:  cfg.Bool("database.log_sql", false),
		})
	})
}

// Options 配置面板。
type Options struct {
	// Enabled 控制是否注入面板。生产环境务必为 false——
	// 面板会暴露 SQL 原文与参数，等于把数据库结构公开展示给访问者。
	Enabled bool

	// MaxSQLEntries 限制面板里保留的 SQL 条数（默认 100）。
	// 一个列表页可能有几百条查询，全渲染会让页面本身变得很慢，
	// 反而掩盖了真正的性能问题。
	MaxSQLEntries int

	// LogSQL 控制面板里是否显示 SQL 原文（含参数）。
	// 默认 false——只显示表名与耗时。面板会注入每个 HTML 页面，
	// 默认不把带用户数据的 SQL 原文暴露出去是更安全的默认；
	// 开发环境想看原文时显式传 true。
	LogSQL bool
}

// Collector 收集单个请求的追踪数据。
//
// 每个请求一个实例，不共享——并发请求之间不会串。
type Collector struct {
	mu sync.Mutex

	started time.Time
	stages  []Stage
	queries []Query

	route  string
	method string
	path   string
	status int

	maxQueries int
}

// Stage 是一个可命名的时间段（如「模板渲染」「中间件」）。
type Stage struct {
	Name string
	Dur  time.Duration
}

// Query 是一条被记录的 SQL。
type Query struct {
	SQL      string
	Duration time.Duration
	Err      error
	At       time.Duration // 相对请求开始的时间点，用于看并发/顺序
}

// Start 开始一个追踪。
func Start(maxQueries int) *Collector {
	if maxQueries <= 0 {
		maxQueries = 100
	}
	return &Collector{started: time.Now(), maxQueries: maxQueries}
}

// Elapsed 返回从开始到现在的耗时。
func (c *Collector) Elapsed() time.Duration { return time.Since(c.started) }

// SetRoute 记录本次请求命中的路由。
func (c *Collector) SetRoute(method, path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.method = method
	c.path = path
}

// SetRouteName 记录命名路由。
func (c *Collector) SetRouteName(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.route = name
}

// SetStatus 记录状态码。
func (c *Collector) SetStatus(code int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status = code
}

// AddStage 记录一段耗时（如模板渲染）。
func (c *Collector) AddStage(name string, d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stages = append(c.stages, Stage{Name: name, Dur: d})
}

// AddQuery 记录一条 SQL。
func (c *Collector) AddQuery(sql string, d time.Duration, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.queries) >= c.maxQueries {
		return
	}
	c.queries = append(c.queries, Query{
		SQL:      sql,
		Duration: d,
		Err:      err,
		At:       time.Since(c.started),
	})
}

// RecordSQL 满足 instrument.Sink：驱动观测钩子按 ctx 里的 Sink 全量转发。
// 语义与 AddQuery 相同，名字分开是为了让两个包各自读起来自然。
func (c *Collector) RecordSQL(sql string, d time.Duration, err error) {
	c.AddQuery(sql, d, err)
}

// Queries 返回已记录的 SQL 副本。
func (c *Collector) Queries() []Query {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Query(nil), c.queries...)
}

// TotalSQLTime 返回所有 SQL 的累计耗时。
func (c *Collector) TotalSQLTime() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	var total time.Duration
	for _, q := range c.queries {
		total += q.Duration
	}
	return total
}

// collectorKey 是 context 里存放 Collector 的键。
type collectorKey struct{}

// From 从请求上下文取 Collector；没有时返回 nil。
func From(c *rise.Context) *Collector {
	if v := c.Request.Context().Value(collectorKey{}); v != nil {
		if col, ok := v.(*Collector); ok {
			return col
		}
	}
	return nil
}

// Middleware 返回注入追踪面板的中间件。
//
// 它做三件事：
//  1. 为每个请求创建 Collector 并放进 context
//  2. 用自己的 ResponseWriter 包住原始 writer，以便在 HTML 响应末尾追加面板
//  3. 把 SQL 观测钩子接到 Collector 上（见 WithDBObserver）
//
// 注意：只对 Content-Type 为 text/html 的响应注入。JSON / 文件下载
// 原样放过——往 JSON 里塞 HTML 会直接破坏响应。
func Middleware(opt Options) rise.Middleware {
	if opt.MaxSQLEntries <= 0 {
		opt.MaxSQLEntries = 100
	}

	return func(c *rise.Context, next rise.Next) error {
		if !opt.Enabled {
			return next()
		}

		col := Start(opt.MaxSQLEntries)
		col.SetRoute(c.Request.Method, c.URL.Path)

		// Collector 放进 context，后续 handler 与 SQL 钩子都能取到
		ctx := contextWithCollector(c.Request.Context(), col)
		c.Request = c.Request.WithContext(ctx)

		// 只在需要时包 writer：它会把响应缓冲起来，
		// 才能判断是不是 HTML、以及在哪插入面板。
		// 不能把 c.Writer 恢复成原 writer：响应体是在中间件链返回之后
		// 才由 serve() 写出的，恢复太早会让它绕过缓冲，面板就永远
		// 拿不到内容。收尾时（FlushResponse）再恢复。
		wrapped := &responseRecorder{ResponseWriter: c.Writer, col: col, opt: opt}
		c.Writer = wrapped

		// 注意：这里只负责「装好」，不负责收尾。
		// 响应体是由 serve() 在中间件链返回之后才写出的，
		// 若在这里 finish，buffer 还是空的——面板会静默丢失。
		// 收尾交给框架的 Flush 钩子（见 Flusher）。
		//
		// 注册必须用 defer：直接调用要等 next() 返回，一旦下游 panic，
		// 注册行被跳过——缓冲的错误页（serve recover 后渲染进本缓冲）
		// 就永远写不出去，客户端只收到空 200。defer 在栈展开时执行，
		// 内层帧先展开先注册，FIFO 收尾顺序与正常流一致。
		defer c.OnResponseFlush(wrapped)
		return next()
	}
}

// FlushResponse 实现 rise.ResponseFlusher：框架在响应写出后调用。
//
// 这里才把缓冲写出去，并把自己从 writer 链上摘掉——
// 之后 c.Writer 仍指向 recorder，若有人再写会重复，所以 finish 有幂等保护。
func (r *responseRecorder) FlushResponse(err error) { r.finish(err) }

// contextWithCollector 把 collector 放进 context。
//
// 同时以 instrument.Sink 身份注册：驱动观测钩子（慢 SQL 那条链路）
// 会按 ctx 转发每一条 SQL 到这里——这是面板里 SQL 列表的唯一来源。
// 查询必须带着请求 ctx 执行（db.Query.WithContext / Model.WithContext），
// 用 context.Background() 的查询不会出现在面板里。
func contextWithCollector(ctx context.Context, col *Collector) context.Context {
	return instrument.WithSink(context.WithValue(ctx, collectorKey{}, col), col)
}

// responseRecorder 缓冲响应，以便在 HTML 末尾插入面板。
//
// 只缓冲小响应：超过 maxBuffer 就转为直通，避免把大文件
// （CSV 导出、图片）整块读进内存。
type responseRecorder struct {
	http.ResponseWriter
	col *Collector
	opt Options

	buf         bytes.Buffer
	status      int
	wroteHeader bool
	passthrough bool
	finished    bool
}

const maxBuffer = 2 << 20 // 2MB

// Unwrap 让框架的 writeTrackerOf 能穿透本缓冲层找到最底层的
// writeTracker（panic 兜底的「是否已开写」判断需要它）。
// 内嵌的是接口类型，内层的 Unwrap 不会自动提升，必须显式转发。
func (r *responseRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

func (r *responseRecorder) WriteHeader(code int) {
	if r.wroteHeader || r.passthrough {
		return
	}
	r.wroteHeader = true
	r.status = code
	r.col.SetStatus(code)

	// 非 HTML 直接放行，不缓冲
	if ct := r.Header().Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "text/html") {
		r.passthrough = true
		r.ResponseWriter.WriteHeader(code)
	}
}

func (r *responseRecorder) Write(p []byte) (int, error) {
	if r.passthrough {
		return r.ResponseWriter.Write(p)
	}
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
		if r.passthrough {
			return r.ResponseWriter.Write(p)
		}
	}

	// 超过上限就转直通：先把已缓冲的写出去。
	// 注意 WriteHeader 必须在这里透传——缓冲模式下状态码一直被压着
	// （要等确定是 HTML 才能决定要不要插面板），若此刻不补上，
	// 底层第一次 Write 会隐式按 200 发头，显式状态码（201/302…）
	// 全部丢失。finish 里还有一次兜底 WriteHeader，但真实 net/http
	// 对迟到的调用只打 "superfluous" 日志、不会改已发出的头。
	if r.buf.Len()+len(p) > maxBuffer {
		r.passthrough = true
		status := r.status
		if status == 0 {
			status = http.StatusOK
		}
		r.ResponseWriter.WriteHeader(status)
		if _, err := r.ResponseWriter.Write(r.buf.Bytes()); err != nil {
			return 0, err
		}
		r.buf.Reset()
		return r.ResponseWriter.Write(p)
	}

	return r.buf.Write(p)
}

// finish 把缓冲内容连同面板写出。
func (r *responseRecorder) finish(err error) {
	if r.finished {
		return
	}
	r.finished = true

	if r.passthrough {
		// 已经边写边发，无法再插入面板；退化为在响应头里带上耗时，
		// 至少留下可观测的痕迹。
		r.Header().Set("X-Trace-Time", r.col.Elapsed().String())
		return
	}

	body := r.buf.Bytes()

	// 渲染前把最终状态告诉 collector——面板在响应写出后渲染，
	// 但 status 可能从未经过 WriteHeader（错误渲染走的是直接 Write）
	r.col.SetStatus(r.finalStatus())

	// 只往完整的 HTML 文档里插，避免往片段里塞导致布局错乱
	if r.isHTMLDocument(body) {
		body = injectPanel(body, renderPanel(r.col, r.opt, err))
		r.Header().Set("Content-Length", fmt.Sprint(len(body)))
	}

	// 用记录下来的状态码；错误路径（errs.Render 直接写 c.Writer 而没调
	// WriteHeader）会落到这里，硬编码 200 会把 500 吞成成功。
	// 缓冲模式下 WriteHeader 是刻意不透传的（要等确定是 HTML 才能决定
	// 要不要插入面板），所以这里必须补上——否则底层默认 200，
	// 500 的错误页会被标成成功。
	status := r.status
	if status == 0 {
		status = http.StatusOK
	}
	r.ResponseWriter.WriteHeader(status)

	_, _ = r.ResponseWriter.Write(body)
}

// isHTMLDocument 判断是否是完整 HTML 文档（有 <html> 或 </body>）。
func (r *responseRecorder) isHTMLDocument(body []byte) bool {
	ct := r.Header().Get("Content-Type")
	if ct != "" && !strings.HasPrefix(ct, "text/html") {
		return false
	}
	lower := bytes.ToLower(body)
	return bytes.Contains(lower, []byte("<html")) || bytes.Contains(lower, []byte("</body>"))
}

// injectPanel 把面板插到 </body> 之前；没有 </body> 就追加到末尾。
func injectPanel(body []byte, panel string) []byte {
	lower := bytes.ToLower(body)
	if i := bytes.LastIndex(lower, []byte("</body>")); i >= 0 {
		out := make([]byte, 0, len(body)+len(panel))
		out = append(out, body[:i]...)
		out = append(out, panel...)
		out = append(out, body[i:]...)
		return out
	}
	return append(body, panel...)
}

// renderPanel 生成面板 HTML。
//
// 内联样式而不是外链 CSS：面板只在开发期出现，
// 为一个调试浮层引入静态资源依赖不值得。
func renderPanel(col *Collector, opt Options, handlerErr error) string {
	total := col.Elapsed()
	queries := col.Queries()
	sqlTotal := col.TotalSQLTime()

	var b strings.Builder
	b.WriteString(`<div id="rise-trace" style="position:fixed;bottom:0;left:0;right:0;z-index:2147483647;`)
	b.WriteString(`font:12px/1.5 ui-monospace,Menlo,Consolas,monospace;background:#1b1b1f;color:#d8d8dc;`)
	b.WriteString(`box-shadow:0 -2px 12px rgba(0,0,0,.35)">`)

	// 折叠条：始终显示总耗时，点击展开详情
	b.WriteString(`<details><summary style="cursor:pointer;padding:6px 12px;background:#26262b;`)
	b.WriteString(`display:flex;gap:16px;align-items:center;outline:none">`)
	fmt.Fprintf(&b, `<b style="color:#7ee787">%s</b>`, esc(total.String()))
	fmt.Fprintf(&b, `<span>SQL %d 条 / %s</span>`, len(queries), esc(sqlTotal.String()))

	// 高亮：SQL 占比超过一半时标红，这是最值得关注的信号
	if total > 0 {
		pct := float64(sqlTotal) / float64(total) * 100
		color := "#d8d8dc"
		if pct >= 50 {
			color = "#ff7b72"
		}
		fmt.Fprintf(&b, `<span style="color:%s">SQL 占比 %.0f%%</span>`, color, pct)
	}

	fmt.Fprintf(&b, `<span>%s %s</span>`, esc(col.method), esc(col.path))
	// 状态码始终显示——只在 >=400 时显示的话，正常请求上看不到，
	// 反而无法确认「这次是 200 还是 3xx」
	statusColor := "#7ee787"
	if col.status >= 500 {
		statusColor = "#ff7b72"
	} else if col.status >= 400 {
		statusColor = "#e3b341"
	}
	fmt.Fprintf(&b, `<span style="color:%s">%d</span>`, statusColor, col.status)
	b.WriteString(`</summary>`)

	b.WriteString(`<div style="max-height:45vh;overflow:auto;padding:10px 12px">`)

	// 错误
	if handlerErr != nil {
		fmt.Fprintf(&b, `<div style="color:#ff7b72;margin-bottom:8px">⚠ %s</div>`, esc(handlerErr.Error()))
	}

	// 阶段耗时
	if len(col.stages) > 0 {
		b.WriteString(`<div style="margin-bottom:8px"><b>阶段</b>`)
		for _, s := range col.stages {
			fmt.Fprintf(&b, `<div style="padding-left:8px">%s — %s</div>`,
				esc(s.Name), esc(s.Dur.String()))
		}
		b.WriteString(`</div>`)
	}

	// SQL 列表：按耗时倒序，慢的最先看到
	if len(queries) > 0 {
		sorted := append([]Query(nil), queries...)
		sort.SliceStable(sorted, func(i, j int) bool {
			return sorted[i].Duration > sorted[j].Duration
		})

		b.WriteString(`<div><b>SQL（按耗时降序）</b>`)
		b.WriteString(`<table style="width:100%;border-collapse:collapse;margin-top:4px">`)
		for _, q := range sorted {
			color := "#d8d8dc"
			if q.Duration >= 100*time.Millisecond {
				color = "#ff7b72"
			} else if q.Duration >= 20*time.Millisecond {
				color = "#e3b341"
			}
			b.WriteString(`<tr><td style="width:80px;color:` + color + `;white-space:nowrap">`)
			b.WriteString(esc(q.Duration.String()))
			b.WriteString(`</td><td style="word-break:break-all;padding-left:8px">`)

			if opt.LogSQL {
				b.WriteString(esc(trimSQL(q.SQL, 300)))
			} else {
				b.WriteString(esc(tableOnly(q.SQL)))
			}
			if q.Err != nil {
				fmt.Fprintf(&b, ` <span style="color:#ff7b72">✗ %s</span>`, esc(q.Err.Error()))
			}
			b.WriteString(`</td></tr>`)
		}
		b.WriteString(`</table></div>`)
	}

	b.WriteString(`</div></details></div>`)
	return b.String()
}

// trimSQL 截断过长的 SQL，保持面板可读。
func trimSQL(sql string, n int) string {
	sql = strings.Join(strings.Fields(sql), " ")
	if len(sql) <= n {
		return sql
	}
	return sql[:n] + "…"
}

// tableOnly 只取表名（LogSQL=false 时用）。
func tableOnly(sql string) string {
	s := strings.TrimSpace(sql)
	upper := strings.ToUpper(s)
	for _, kw := range []string{" FROM ", " INTO ", " UPDATE "} {
		if i := strings.Index(upper, kw); i >= 0 {
			rest := strings.Fields(strings.TrimLeft(s[i+len(kw):], " "))
			if len(rest) > 0 {
				return strings.Trim(rest[0], `"'`+"`")
			}
		}
	}
	return trimSQL(sql, 80)
}

// esc 转义 HTML。
func esc(s string) string { return html.EscapeString(s) }

// DBObserver 返回一个可以交给 pgx.Conn.SetObserver 的钩子，
// 把每条 SQL 记进当前请求的 Collector。
//
// 与 instrument 的分工：instrument 写日志（生产用，慢的才记），
// 这里全量收集（开发用，面板里要看到每条查询）。
// 两者可以同时挂——一个 SetObserver 会覆盖另一个，
// 因此需要同时用时用 Chain 组合：
//
//	conn.SetObserver(trace.Chain(
//	    trace.DBObserver(),
//	    instrument.New(opt).Observe,
//	))
func DBObserver() func(ctx context.Context, sql string, args []any, d time.Duration, err error) {
	return func(ctx context.Context, sql string, args []any, d time.Duration, err error) {
		v := ctx.Value(collectorKey{})
		if v == nil {
			return
		}
		col, ok := v.(*Collector)
		if !ok {
			return
		}
		col.AddQuery(sql, d, err)
	}
}

// Observer 是 db 驱动的观测钩子签名。
type Observer func(ctx context.Context, sql string, args []any, d time.Duration, err error)

// Chain 把多个观测钩子串成一个（按顺序调用）。
//
// 为什么需要：pgx.Conn 只有一个 SetObserver 槽位，
// 而「日志告警」和「Trace 面板」是两个独立的关注点。
// 硬编码优先级会把两者耦死，Chain 让调用方自己决定组合。
func Chain(observers ...Observer) Observer {
	return func(ctx context.Context, sql string, args []any, d time.Duration, err error) {
		for _, o := range observers {
			if o != nil {
				o(ctx, sql, args, d, err)
			}
		}
	}
}

// finalStatus 返回最终状态码（未设置时为 200）。
func (r *responseRecorder) finalStatus() int {
	if r.status != 0 {
		return r.status
	}
	return http.StatusOK
}
