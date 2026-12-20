// Command dummylib writes a library of generated CBZ files for load measurements.
// Every title and image is synthetic; no real artwork or names are used.
//
//	go run ./cmd/dummylib -out /tmp/dummy-library -series 5500 -books 7500
package main

import (
	"archive/zip"
	"bytes"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"os"
	"path/filepath"
)

func main() {
	out := flag.String("out", "", "directory to create (must not exist)")
	series := flag.Int("series", 5500, "number of series folders")
	books := flag.Int("books", 7500, "number of books, spread over the series")
	flag.Parse()
	if *out == "" || *series < 1 || *books < *series {
		log.Fatal("need -out, -series >= 1 and -books >= -series")
	}
	if _, err := os.Stat(*out); err == nil {
		log.Fatalf("%s already exists", *out)
	}
	for i := range *books {
		s := i % *series
		vol := i / *series
		page := cover(s)
		path := filepath.Join(*out, fmt.Sprintf("Dummy Series %05d", s), fmt.Sprintf("Vol %d.cbz", vol+1))
		if err := write(path, page); err != nil {
			log.Fatal(err)
		}
	}
}

func cover(n int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 60, 90))
	c := color.RGBA{uint8(n * 37), uint8(n * 91), uint8(n * 13), 255}
	for y := range 90 {
		for x := range 60 {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		log.Fatal(err)
	}
	return buf.Bytes()
}

func write(path string, page []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, err := z.Create("001.png")
	if err != nil {
		return err
	}
	if _, err = w.Write(page); err != nil {
		return err
	}
	if err = z.Close(); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}
