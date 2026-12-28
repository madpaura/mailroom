# Needs Go 1.21+ (it fetches the version in go.mod itself) and a C compiler (for SQLite).
TAGS = sqlite_fts5,sqlite_omit_load_extension,osusergo,netgo
build:
	CGO_ENABLED=1 CGO_CFLAGS="-O3 -DSQLITE_DEFAULT_MEMSTATUS=0" go build -trimpath -tags $(TAGS) -ldflags '-s -w -extldflags "-static"' -o mailroom .
install: build
	./install.sh
test:
	go test -tags $(TAGS) ./...
# The desktop app. Needs Node.js as well; the Windows one also needs gcc-mingw-w64-x86-64.
desktop: build
	mkdir -p desktop/bin/linux && cp mailroom desktop/bin/linux/
	cd desktop && npm ci && npm run dist:linux
desktop-windows:
	mkdir -p desktop/bin/windows
	GOOS=windows GOARCH=amd64 CGO_ENABLED=1 CC=x86_64-w64-mingw32-gcc CGO_CFLAGS="-O3 -DSQLITE_DEFAULT_MEMSTATUS=0" go build -trimpath -tags $(TAGS) -ldflags '-s -w -extldflags "-static"' -o desktop/bin/windows/mailroom.exe .
	cd desktop && npm ci && npm run dist:windows
.PHONY: build install test desktop desktop-windows
