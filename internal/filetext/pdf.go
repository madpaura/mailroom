package filetext

import (
	"context"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/webassembly"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
)

// The PDF reader is Chrome's, compiled to WebAssembly. Starting it takes a
// moment and some memory, so it stays up while there is work and is closed by
// Idle.
//
// CacheDir, when set, keeps the prepared reader on disk for a faster start.
var CacheDir string

var pdf struct {
	sync.Mutex
	pool pdfium.Pool
	stop context.CancelFunc
}

// Idle frees what reading PDFs needed.
func Idle() {
	pdf.Lock()
	defer pdf.Unlock()
	closePDF()
}

func closePDF() {
	if pdf.pool != nil {
		pdf.pool.Close()
		pdf.stop()
		pdf.pool = nil
	}
}

func startPDF() error {
	if pdf.pool != nil {
		return nil
	}
	ctx, stop := context.WithCancel(context.Background())
	rc := wazero.NewRuntimeConfig().WithCoreFeatures(api.CoreFeaturesV2 | experimental.CoreFeaturesExceptionHandling).
		WithCloseOnContextDone(true).WithMemoryLimitPages(16 << 10) // 1 GB
	if CacheDir != "" {
		if c, err := wazero.NewCompilationCacheWithDir(CacheDir); err == nil {
			rc = rc.WithCompilationCache(c)
		}
	}
	p, err := webassembly.Init(webassembly.Config{Context: ctx, MinIdle: 0, MaxIdle: 1, MaxTotal: 1,
		FSConfig: wazero.NewFSConfig(), Stdout: io.Discard, Stderr: io.Discard,
		RuntimeConfig: rc})
	if err != nil {
		stop()
		return err
	}
	pdf.pool, pdf.stop = p, stop
	return nil
}

func readPDF(ctx context.Context, b []byte) (string, error) {
	pdf.Lock()
	defer pdf.Unlock()
	if err := startPDF(); err != nil {
		return "", err
	}
	// Only ending the whole reader stops a page that takes forever.
	halt := context.AfterFunc(ctx, pdf.stop)
	var out strings.Builder
	err := pdfPages(ctx, b, &out)
	if !halt() {
		closePDF()
		err = context.Cause(ctx)
	}
	if out.Len() > 0 { // some pages are better than none
		return out.String(), nil
	}
	return "", err
}

func pdfPages(ctx context.Context, b []byte, out *strings.Builder) error {
	in, err := pdf.pool.GetInstance(20 * time.Second)
	if err != nil {
		return err
	}
	defer in.Close()
	doc, err := in.OpenDocument(&requests.OpenDocument{File: &b})
	if err != nil {
		if strings.Contains(err.Error(), "password") {
			return errLocked
		}
		return err
	}
	n, err := in.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: doc.Document})
	if err != nil {
		return err
	}
	for i := 0; i < n.PageCount && out.Len() < MaxText && ctx.Err() == nil; i++ {
		t, err := in.GetPageText(&requests.GetPageText{Page: requests.Page{ByIndex: &requests.PageByIndex{Document: doc.Document, Index: i}}})
		if err != nil {
			continue
		}
		out.WriteString(t.Text)
		out.WriteByte('\n')
	}
	return nil
}
