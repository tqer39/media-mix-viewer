// Command imagebench compares WebP and AVIF renditions of real pages.
//
//	go run ./cmd/imagebench -max-edge 2048 path/to/a.cbz [more.cbz ...]
//
// It prints only aggregate numbers (page count, sizes, encode times), never file or
// entry names, so the output can be pasted into a public issue or PR.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"image"
	"io"
	"os"
	"slices"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/archive"
	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/imaging"
)

type result struct {
	bytes int64
	times []time.Duration
}

func main() {
	maxEdge := flag.Int("max-edge", 2048, "longest edge of the rendition")
	webpQ := flag.Int("webp-quality", 75, "WebP quality")
	avifQ := flag.Int("avif-quality", 55, "AVIF quality")
	limit := flag.Int("pages", 0, "stop after this many pages in total (0 = all)")
	flag.Parse()
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: imagebench [flags] book.cbz ...")
		os.Exit(2)
	}

	formats := []struct {
		f config.ImageFormat
		q int
	}{{config.FormatWebP, *webpQ}, {config.FormatAVIF, *avifQ}}
	results := map[config.ImageFormat]*result{}
	for _, f := range formats {
		results[f.f] = &result{}
	}
	var pages int
	var original int64
	var srcPixels, outPixels float64

	for _, path := range flag.Args() {
		err := archive.Walk(path, func(_ archive.PageEntry, r io.Reader) error {
			if *limit > 0 && pages >= *limit {
				return nil
			}
			raw, err := io.ReadAll(r)
			if err != nil {
				return err
			}
			img, _, err := image.Decode(bytes.NewReader(raw))
			if err != nil {
				return nil // skip unreadable pages
			}
			small := imaging.Downscale(img, *maxEdge)
			pages++
			original += int64(len(raw))
			srcPixels += float64(img.Bounds().Dx() * img.Bounds().Dy())
			outPixels += float64(small.Bounds().Dx() * small.Bounds().Dy())
			for _, f := range formats {
				var buf bytes.Buffer
				start := time.Now()
				if err := imaging.Encode(&buf, small, f.f, f.q); err != nil {
					return err
				}
				res := results[f.f]
				res.times = append(res.times, time.Since(start))
				res.bytes += int64(buf.Len())
			}
			return nil
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
	}
	if pages == 0 {
		fmt.Fprintln(os.Stderr, "no readable pages")
		os.Exit(1)
	}

	fmt.Printf("pages: %d, avg source %.1f MP / %.0f KiB, avg output %.1f MP (max edge %d)\n",
		pages, srcPixels/float64(pages)/1e6, float64(original)/float64(pages)/1024, outPixels/float64(pages)/1e6, *maxEdge)
	fmt.Println("| format | quality | avg size (KiB) | vs source | encode avg (ms) | encode p95 (ms) |")
	fmt.Println("| --- | --- | --- | --- | --- | --- |")
	for _, f := range formats {
		res := results[f.f]
		slices.Sort(res.times)
		var total time.Duration
		for _, d := range res.times {
			total += d
		}
		p95 := res.times[min(len(res.times)-1, len(res.times)*95/100)]
		fmt.Printf("| %s | %d | %.0f | %.0f%% | %.0f | %.0f |\n", f.f, f.q,
			float64(res.bytes)/float64(pages)/1024, 100*float64(res.bytes)/float64(original),
			float64(total.Milliseconds())/float64(pages), float64(p95.Milliseconds()))
	}
}
