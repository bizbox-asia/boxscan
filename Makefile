APP := boxscan
CLI := boxscan-cli
DIST := dist
LDFLAGS := -s -w
TARGETS := darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64 windows/arm64

.PHONY: all build build-all test vet clean

all: build

build:
	go build -trimpath -ldflags="$(LDFLAGS)" -o $(APP) ./cmd/boxscan
	go build -trimpath -ldflags="$(LDFLAGS)" -o $(CLI) ./cmd/boxscan-cli

build-all:
	@mkdir -p $(DIST)
	@for target in $(TARGETS); do \
		os=$${target%/*}; \
		arch=$${target#*/}; \
		ext=""; \
		if [ "$$os" = "windows" ]; then ext=".exe"; fi; \
		echo "Building $$os/$$arch..."; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags="$(LDFLAGS)" -o $(DIST)/$(APP)-$$os-$$arch$$ext ./cmd/boxscan || exit 1; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags="$(LDFLAGS)" -o $(DIST)/$(CLI)-$$os-$$arch$$ext ./cmd/boxscan-cli || exit 1; \
	done

test:
	go test -v ./...

vet:
	go vet ./...

clean:
	rm -rf $(DIST) $(CLI)
