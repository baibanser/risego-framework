// 示例博客：一个 TP 风格的完整模块，用来验证迁移指南里的写法。
//
//	cd examples/blog && go run .          # http://127.0.0.1:8000
//	go run . :9000                        # 指定端口
//
// 需要本地 PostgreSQL。连接信息在 config/database.yaml，
// 可用 DATABASE_DATABASE / DATABASE_USERNAME / DATABASE_PASSWORD 覆盖。
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	rise "github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/exception"

	// Trace 面板：config/app.yaml 的 app.trace=true 且 debug 时自动挂载。
	_ "github.com/baibanser/risego-framework/trace"

	"github.com/baibanser/risego-framework/examples/blog/route"
)

func main() {
	app := rise.New()
	if err := app.Boot(rise.WithBasePath(".")); err != nil {
		log.Fatal(err)
	}
	defer app.Close()

	app.SetErrorRenderer(&exception.Renderer{Debug: app.IsDebug()})

	if err := ensureSchema(app); err != nil {
		log.Fatalf("初始化数据库失败: %v\n请检查 config/database.yaml 或环境变量", err)
	}

	route.Register(app)

	addr := ""
	if len(os.Args) > 1 {
		addr = os.Args[1]
	}
	fmt.Println("示例博客已启动 →", app.Config().String("app.addr", "127.0.0.1:8000"))
	if err := app.Run(addr); err != nil {
		log.Fatal(err)
	}
}

// schema 是示例用的建表语句。
//
// 真实项目不要这样建表——用 goose 或 atlas 管理迁移，
// 把 DDL 放进 database/migrations/ 并在部署前执行。
const schema = `
CREATE TABLE IF NOT EXISTS post (
    id         BIGSERIAL PRIMARY KEY,
    title      TEXT NOT NULL,
    body       TEXT NOT NULL DEFAULT '',
    status     INT NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS comment (
    id         BIGSERIAL PRIMARY KEY,
    post_id    BIGINT NOT NULL REFERENCES post(id) ON DELETE CASCADE,
    author     TEXT NOT NULL,
    body       TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_comment_post ON comment (post_id);
`

// seedPosts 是首次运行时的示例数据。
// 注意让数据形状不巧合：每篇文章的评论数不同，这样关联取值方向写反了能立刻发现。
var seedPosts = []struct {
	title    string
	body     string
	comments []struct{ author, body string }
}{
	{
		title: "为什么从 ThinkPHP 迁到 Go",
		body:  "同样的路由、同样的查询链、同样的验证规则字符串，但错误从运行期提前到了编译期。\n这篇文章记录迁移过程中真实遇到的坑，以及哪些地方必须改变思维方式。",
		comments: []struct{ author, body string }{
			{"张三", "写得很实在，尤其是获取器那段。"},
			{"李四", "想问下分页要不要自己写模板？"},
		},
	},
	{
		title: "查询构造器的写时复制",
		body:  "TP 的链式调用返回的是同一个对象，所以复用一个基础查询很容易踩坑。\nGo 这边每次链式调用都返回副本，代价是每步 64 字节分配。",
		comments: []struct{ author, body string }{
			{"王五", "这个设计我喜欢，省了很多诡异 bug。"},
		},
	},
	{
		title: "模板转义默认值反了",
		body:  "ThinkPHP 的 {$var} 默认不转义，这是 XSS 的主要来源之一。\nRiseGo 跟随 Go 的安全默认，需要输出原始 HTML 时显式写 |raw。迁移时这个差异必须一个个检查。",
	},
}

// ensureSchema 建表并在空库时灌入示例数据（幂等）。
func ensureSchema(app *rise.App) error {
	conn, err := app.DB()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if _, err := conn.Exec(ctx, schema); err != nil {
		return fmt.Errorf("建表失败: %w", err)
	}

	var n int64
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM post").Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}

	for _, sp := range seedPosts {
		var id int64
		err := conn.QueryRow(ctx,
			`INSERT INTO post (title, body, status) VALUES ($1, $2, 1) RETURNING id`,
			sp.title, sp.body,
		).Scan(&id)
		if err != nil {
			return err
		}

		for _, cm := range sp.comments {
			if _, err := conn.Exec(ctx,
				`INSERT INTO comment (post_id, author, body) VALUES ($1, $2, $3)`,
				id, cm.author, cm.body,
			); err != nil {
				return err
			}
		}
	}

	log.Printf("已灌入 %d 篇示例文章", len(seedPosts))
	return nil
}
