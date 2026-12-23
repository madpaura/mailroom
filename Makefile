# Needs Go 1.21+ (it fetches the version in go.mod itself) and a C compiler (for SQLite).
TAGS = sqlite_fts5,sqlite_omit_load_extension,osusergo,netgo
build:
	CGO_ENABLED=1 CGO_CFLAGS="-O3 -DSQLITE_DEFAULT_MEMSTATUS=0" go build -trimpath -tags $(TAGS) -ldflags '-s -w -extldflags "-static"' -o mailroom .
install: build
	./install.sh
test:
	go test -tags $(TAGS) ./...
.PHONY: build install test
