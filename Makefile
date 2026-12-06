# 开发快捷命令。CI 跑的是同一套，本地先过一遍能省一次往返。
#
#	make            # lint + test
#	make race       # 提交前必须过
#	make build      # 编译 CLI 到 bin/rise（版本号来自 git describe）
#	make smoke      # rise new 一个临时项目并构建（端到端）

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

GO ?= go

.PHONY: all test race cover lint fmt fmt-check vet staticcheck doc bench build smoke clean \
        s1 s2 s3 s4

all: lint test

test:
	$(GO) test ./...

race:
	$(GO) test -race ./...

cover:
	$(GO) test -coverprofile=coverage.out ./... >/dev/null
	$(GO) tool cover -func=coverage.out | tail -1

lint: fmt-check vet staticcheck doc

fmt:
	gofmt -l -w .

# 格式不一致的代码不该进主分支：评审看不出差异，diff 会无端变脏。
fmt-check:
	@unformatted=$$(gofmt -l .); \
	if [ -n "$$unformatted" ]; then \
		echo "以下文件未格式化，请执行 make fmt："; \
		echo "$$unformatted"; \
		exit 1; \
	fi

vet:
	$(GO) vet ./...

staticcheck:
	$(GO) run honnef.co/go/tools/cmd/staticcheck@latest ./...

# 导出符号必须有文档注释（pkg.go.dev 上缺注释很不专业）
doc:
	$(GO) run ./tools/doccheck

bench:
	$(GO) test -run=XXX -bench=. -benchmem ./...

build:
	@mkdir -p bin
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/rise ./cmd/rise
	@echo "built bin/rise $(VERSION)"

# 端到端：生成项目 → 构建 → 生成路由 → 再构建 → 生成控制器 → 再构建
smoke: build
	@tmp=$$(mktemp -d); \
	cd $$tmp && $(CURDIR)/bin/rise new smoke --module smoke --framework $(CURDIR) >/dev/null; \
	cd $$tmp/smoke && $(GO) build ./... && $(CURDIR)/bin/rise route:gen >/dev/null && \
	$(GO) build ./... && $(CURDIR)/bin/rise make:controller index/Post >/dev/null && \
	$(GO) build ./... && echo "smoke ok → $$tmp/smoke"

clean:
	rm -rf bin coverage.out

# 形态验证程序（M0 遗留，保留作为最小复现）
s1:
	$(GO) run ./spikes/s1_orm
s2:
	$(GO) run ./spikes/s2_where
s3:
	$(GO) run ./spikes/s3_router
s4:
	$(GO) run ./spikes/s4_response
