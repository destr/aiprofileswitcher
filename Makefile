.PHONY: build test vet fmt clean

build:
	go build -o aps ./cmd/aps

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

clean:
	rm -f aps
