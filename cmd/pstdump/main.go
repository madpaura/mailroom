// Command pstdump prints a summary of a PST or OST file, for checking the reader.
package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"mailroom/internal/pst"
)

func main() {
	for _, path := range os.Args[1:] {
		f, err := pst.Open(path)
		if err != nil {
			fmt.Println(path, err)
			continue
		}
		fs, dmg := f.Folders()
		total, bad, html, text, atts, abytes, nobody := 0, 0, 0, 0, 0, int64(0), 0
		for _, fo := range fs {
			fmt.Printf("  %-60s %-18s %d\n", strings.Join(fo.Path, "/"), fo.Class, len(fo.Messages))
			for _, id := range fo.Messages {
				total++
				m, err := f.Message(id)
				if err != nil {
					bad++
					fmt.Println("   !", id, err)
					continue
				}
				switch {
				case m.HTML != "":
					html++
				case m.Text != "":
					text++
				default:
					nobody++
				}
				for _, a := range m.Attach {
					atts++
					if r := a.Open(); r != nil {
						n, err := io.Copy(io.Discard, r)
						if err != nil {
							fmt.Println("   ! attachment", a.Name, err)
						}
						abytes += n
					}
				}
				if os.Getenv("V") != "" {
					fmt.Printf("    %s | %s | %q | %s <%s> | to=%d att=%d html=%d text=%d %v\n", m.Class, m.Date.Format("2006-01-02 15:04"), m.Subject, m.From.Name, m.From.Email, len(m.To), len(m.Attach), len(m.HTML), len(m.Text), m.Categories)
				}
			}
		}
		fmt.Printf("%s: %d messages, %d unreadable, %d damaged pages; %d html %d text %d none; %d attachments, %d bytes\n", path, total, bad, dmg, html, text, nobody, atts, abytes)
		f.Close()
	}
}
