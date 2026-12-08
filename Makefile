BIN := bin/sokki
SHERPA_BIN := bin/sokki-sherpa

.PHONY: build build-sherpa run test test-sherpa test-e2e fmt vet clean

build:
	go build -o $(BIN) ./cmd/sokki

## ReazonSpeech (sherpa-onnx, cgo) 付き。dylib は Go のモジュールキャッシュから読む
build-sherpa:
	CGO_ENABLED=1 go build -tags sherpa -o $(SHERPA_BIN) ./cmd/sokki

test-sherpa:
	CGO_ENABLED=1 go test -tags sherpa ./internal/reazon/ ./internal/app/ ./internal/eval/

run: build
	./$(BIN)

test:
	go test ./...

## 実機テスト: whisper-server と実モデルを使う (音声デバイスは使わない)
test-e2e:
	MEETSCRIBE_E2E=1 go test ./... -run Integration -v

fmt:
	gofmt -w .

vet:
	go vet ./...

clean:
	rm -rf bin
