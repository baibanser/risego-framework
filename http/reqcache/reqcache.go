// Package reqcache 提供请求级响应缓存（对应 ThinkPHP 的 request_cache）。
//
// 用法：把中间件挂到路由或分组上，GET/HEAD 的成功响应（200）在 TTL 内
// 直接回放缓存，不再执行 handler：
//
//	app.Use(reqcache.Middleware(app.Cache(), 60*time.Second))
//	app.Get("/posts", listPosts)   // 同一 URL 60 秒内只查一次库
//
// 缓存键 = 请求方法 + 完整 URI（含查询参数）；响应头里的 X-Rise-Cache
// 标记命中情况（HIT / MISS / BYPASS），便于排查。
//
// 与 trace 面板共存：面板只加在 HTML 尾部，缓存存的是追加面板**之前**
// 的内容（见 app.go 的 ResponseFlusher 链），不会把调试面板缓存进生产内容。
package reqcache

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/cache"
)

// cachedHeaderSep 是缓存快照的行分隔符。
//
// 缓存值必须是 JSON 友好的基础类型（cache.Store 的编解码保证跨驱动
// 一致：结构体取回会变成 map），因此用 []byte 自打包：
// 第 1 行状态码，第 2 行 Content-Type，其余是响应体。
const cachedHeaderSep = '\n'

// cached 是缓存里存的响应快照（解码后的内存形态）。
//
// 只存状态码、Content-Type 和响应体——Set-Cookie 这类头不缓存
// （会话级信息回放给另一个用户是事故），与 TP 的 request_cache 一致。
type cached struct {
	Status int
	CT     string
	Body   []byte
}

func encodeCached(status int, ct string, body []byte) []byte {
	head := fmt.Sprintf("%d\n%s\n", status, ct)
	out := make([]byte, 0, len(head)+len(body))
	out = append(out, head...)
	return append(out, body...)
}

func decodeCached(v any) (*cached, bool) {
	raw, ok := v.([]byte)
	if !ok {
		return nil, false
	}
	// 状态码行
	i := bytes.IndexByte(raw, cachedHeaderSep)
	if i < 0 {
		return nil, false
	}
	status, err := strconv.Atoi(string(raw[:i]))
	if err != nil {
		return nil, false
	}
	// Content-Type 行
	rest := raw[i+1:]
	j := bytes.IndexByte(rest, cachedHeaderSep)
	if j < 0 {
		return nil, false
	}
	return &cached{
		Status: status,
		CT:     string(rest[:j]),
		Body:   rest[j+1:],
	}, true
}

// Middleware 返回请求缓存中间件。
//
//	store 用 app.Cache() 或任何 cache.Store 实现；
//	ttl 缓存有效期，<=0 表示永不过期（直到手动 Clear）。
func Middleware(store cache.Store, ttl time.Duration) rise.Middleware {
	return func(c *rise.Context, next rise.Next) error {
		// 只缓存幂等的读取请求
		if c.Method != http.MethodGet && c.Method != http.MethodHead {
			return next()
		}
		key := "reqcache:" + c.Method + ":" + c.URL.RequestURI()
		ctx := c.Context()

		// 命中：直接回放，不进入 handler。
		// ErrResponseWritten 是框架的官方通道——serve 看到它就不再输出。
		if v, ok, err := store.Get(ctx, key); err == nil && ok {
			if cd, ok2 := decodeCached(v); ok2 {
				h := c.Writer.Header()
				if cd.CT != "" {
					h.Set("Content-Type", cd.CT)
				}
				h.Set("X-Rise-Cache", "HIT")
				c.Writer.WriteHeader(cd.Status)
				_, _ = c.Writer.Write(cd.Body)
				return rise.ErrResponseWritten
			}
		}

		// 未命中：先打 MISS 标记（命中路径会覆盖为 HIT，放弃缓存的
		// 路径会在直通前改写为 BYPASS）。
		c.Writer.Header().Set("X-Rise-Cache", "MISS")

		rec := &responseRecorder{
			ResponseWriter: c.Writer,
			key:            key,
			store:          store,
			ttl:            ttl,
			ctx:            ctx,
		}
		c.Writer = rec
		err := next()

		// 响应体是 serve() 在中间件链返回之后才写出的，
		// 所以回放与入缓存都必须挂到 ResponseFlusher 钩子上（见 app.go）。
		c.OnResponseFlush(rec)
		return err
	}
}

// maxCacheBody 单个响应的缓存上限，超过就放弃缓存（直通）。
// 避免 CSV 导出这类大响应把内存吃满。
const maxCacheBody = 1 << 20 // 1MB

// responseRecorder 缓冲响应，待框架收尾钩子回放并写入缓存。
type responseRecorder struct {
	http.ResponseWriter

	key   string
	store cache.Store
	ttl   time.Duration
	ctx   context.Context

	buf         bytes.Buffer
	status      int
	wroteHeader bool
	bypass      bool // 放弃缓存：非 200 / 超大响应 / 头部已直通
	finished    bool
}

func (r *responseRecorder) WriteHeader(code int) {
	if r.wroteHeader {
		return
	}
	r.wroteHeader = true
	r.status = code
	if code != http.StatusOK {
		r.bypass = true
		// 非 200 必须立即透传状态码：缓冲只为缓存 200 服务，
		// 错误状态不该也不可能等 flush——flush 对 bypass 直接返回，
		// 状态码会永远丢失，客户端拿到 200 的错误页（实测 418→200）。
		r.Header().Set("X-Rise-Cache", "BYPASS")
		r.ResponseWriter.WriteHeader(code)
	}
	// 200 则缓冲：status 记下来，flush 时统一写出
}

func (r *responseRecorder) Write(p []byte) (int, error) {
	if r.bypass {
		return r.direct(p)
	}
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
		if r.bypass {
			return r.direct(p)
		}
	}
	if r.buf.Len()+len(p) > maxCacheBody {
		r.bypass = true
		return r.direct(p)
	}
	return r.buf.Write(p)
}

// direct 绕过缓冲直写底层 writer（放弃缓存的路径）。
func (r *responseRecorder) direct(p []byte) (int, error) {
	if !r.wroteHeader {
		// 超限 bypass 且状态未记录：默认 200 直通，标记后写体
		r.Header().Set("X-Rise-Cache", "BYPASS")
		r.ResponseWriter.WriteHeader(http.StatusOK)
		r.wroteHeader = true
	}
	return r.ResponseWriter.Write(p)
}

// FlushResponse 实现 rise.ResponseFlusher：框架在响应写出后调用。
func (r *responseRecorder) FlushResponse(handlerErr error) {
	if r.finished {
		return
	}
	r.finished = true

	if r.bypass {
		return // 内容已经直通写出，没什么可做的
	}

	status := r.status
	if status == 0 {
		status = http.StatusOK
	}
	if handlerErr != nil {
		// handler 出错：内容照常回放（缓冲模式必须有人把它写出去），
		// 但不入缓存，并打 BYPASS 标记。
		r.Header().Set("X-Rise-Cache", "BYPASS")
	}
	r.ResponseWriter.WriteHeader(status)
	if r.buf.Len() > 0 {
		_, _ = r.ResponseWriter.Write(r.buf.Bytes())
	}

	// 只缓存「handler 成功 + 200 + 有内容」的响应。
	// 错误页虽然也经过缓冲，但缓存一次 500 会把故障放大 TTL 倍。
	if handlerErr == nil && status == http.StatusOK && r.buf.Len() > 0 {
		_ = r.store.Set(r.ctx, r.key, encodeCached(status, r.Header().Get("Content-Type"), r.buf.Bytes()), r.ttl)
	}
}
