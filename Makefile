.PHONY: test race bench vet fmt s1 s2 s3 s4

test:
	go test ./...

race:
	go test -race ./...

bench:
	go test -run=XXX -bench=. -benchmem .

vet:
	go vet ./...

fmt:
	gofmt -l -w .

s1:
	go run ./spikes/s1_orm
s2:
	go run ./spikes/s2_where
s3:
	go run ./spikes/s3_router
s4:
	go run ./spikes/s4_response
