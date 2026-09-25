// heic2jpg konverterar HEIC/HEIF-bilder till JPEG.
//
// Användning:
//   - Dra och släpp bilder och/eller mappar på heic2jpg.exe
//   - Eller dubbelklicka på heic2jpg.exe för att konvertera alla HEIC-bilder
//     i mappen där programmet ligger (inklusive undermappar).
//
// JPEG-filen sparas bredvid originalet med samma namn. Befintliga filer
// skrivs aldrig över. EXIF (datum, GPS, kamera) och färgprofil följer med.
//
// Copyright (C) 2026 Kim Hedlund. Licensierad under AGPL-3.0, se LICENSE.
package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"image/jpeg"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/gen2brain/heic"
)

const jpegQuality = 92

func main() {
	fmt.Println("HEIC till JPEG")
	fmt.Println("==============")
	fmt.Println()

	roots := os.Args[1:]
	if len(roots) == 0 {
		exe, err := os.Executable()
		if err != nil {
			exitWithPause("Kunde inte hitta programmets mapp: %v", err)
		}
		roots = []string{filepath.Dir(exe)}
		fmt.Printf("Letar efter HEIC-bilder i: %s\n\n", roots[0])
	}

	files := findHeicFiles(roots)
	if len(files) == 0 {
		exitWithPause("Hittade inga HEIC-bilder.\n\nTips: dra och släpp bilder eller en mapp på heic2jpg.exe.")
	}
	fmt.Printf("Hittade %d HEIC-bild(er). Konverterar...\n\n", len(files))

	var progress, done, skipped, failed atomic.Int32
	var printMu sync.Mutex
	report := func(format string, a ...any) {
		printMu.Lock()
		defer printMu.Unlock()
		fmt.Printf("[%d/%d] "+format+"\n", append([]any{progress.Add(1), len(files)}, a...)...)
	}

	jobs := make(chan string)
	var wg sync.WaitGroup
	for range min(runtime.NumCPU(), 4) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for src := range jobs {
				dst, err := convert(src)
				switch {
				case err == errExists:
					skipped.Add(1)
					report("Hoppar över %s (%s finns redan)", filepath.Base(src), filepath.Base(dst))
				case err != nil:
					failed.Add(1)
					report("FEL: %s: %v", filepath.Base(src), err)
				default:
					done.Add(1)
					report("%s -> %s", filepath.Base(src), filepath.Base(dst))
				}
			}
		}()
	}
	for _, f := range files {
		jobs <- f
	}
	close(jobs)
	wg.Wait()

	fmt.Println()
	msg := fmt.Sprintf("Klart! %d konverterade", done.Load())
	if s := skipped.Load(); s > 0 {
		msg += fmt.Sprintf(", %d hoppades över", s)
	}
	if f := failed.Load(); f > 0 {
		msg += fmt.Sprintf(", %d misslyckades", f)
	}
	exitWithPause("%s.", msg)
}

func findHeicFiles(roots []string) []string {
	var files []string
	for _, root := range roots {
		info, err := os.Stat(root)
		if err != nil {
			fmt.Printf("Kan inte läsa %s: %v\n", root, err)
			continue
		}
		if !info.IsDir() {
			if isHeic(root) {
				files = append(files, root)
			}
			continue
		}
		filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && isHeic(path) {
				files = append(files, path)
			}
			return nil
		})
	}
	return files
}

func isHeic(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".heic" || ext == ".heif"
}

var errExists = fmt.Errorf("finns redan")

func convert(src string) (string, error) {
	dst := strings.TrimSuffix(src, filepath.Ext(src)) + ".jpg"
	if _, err := os.Stat(dst); err == nil {
		return dst, errExists
	}

	data, err := os.ReadFile(src)
	if err != nil {
		return dst, err
	}
	img, err := heic.Decode(bytes.NewReader(data))
	if err != nil {
		return dst, fmt.Errorf("kunde inte läsa bilden: %w", err)
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return dst, err
	}
	out := insertMetadata(buf.Bytes(), data)

	// O_EXCL så att vi aldrig skriver över en fil som dykt upp under tiden.
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return dst, err
	}
	if _, err := f.Write(out); err != nil {
		f.Close()
		os.Remove(dst)
		return dst, err
	}
	if err := f.Close(); err != nil {
		os.Remove(dst)
		return dst, err
	}

	if info, err := os.Stat(src); err == nil {
		os.Chtimes(dst, info.ModTime(), info.ModTime())
	}
	return dst, nil
}

func exitWithPause(format string, a ...any) {
	fmt.Printf(format+"\n", a...)
	fmt.Println()
	fmt.Print("Tryck Enter för att stänga...")
	bufio.NewReader(os.Stdin).ReadString('\n')
	os.Exit(0)
}

// --- Metadata: EXIF och ICC-färgprofil från HEIC till JPEG ---

// insertMetadata lägger in EXIF (APP1) och ICC-profil (APP2) direkt efter SOI.
func insertMetadata(jpg, heicData []byte) []byte {
	exif, icc := heicMetadata(heicData)
	if exif == nil && icc == nil {
		return jpg
	}

	var out bytes.Buffer
	out.Write(jpg[:2]) // SOI
	if exif != nil && len(exif)+8 <= 0xFFFF {
		writeSegment(&out, 0xE1, append([]byte("Exif\x00\x00"), exif...))
	}
	if icc != nil {
		const chunk = 65519 // max nyttolast per APP2 efter "ICC_PROFILE\0" + 2 byte
		count := (len(icc) + chunk - 1) / chunk
		if count <= 255 {
			for i := 0; i < count; i++ {
				part := icc[i*chunk : min((i+1)*chunk, len(icc))]
				seg := append([]byte("ICC_PROFILE\x00"), byte(i+1), byte(count))
				writeSegment(&out, 0xE2, append(seg, part...))
			}
		}
	}
	out.Write(jpg[2:])
	return out.Bytes()
}

func writeSegment(w *bytes.Buffer, marker byte, payload []byte) {
	w.Write([]byte{0xFF, marker})
	binary.Write(w, binary.BigEndian, uint16(len(payload)+2))
	w.Write(payload)
}

// heicMetadata hämtar EXIF (TIFF-data) och ICC-profil ur HEIC-filens meta-box.
func heicMetadata(data []byte) (exif, icc []byte) {
	var meta []byte
	eachBox(data, func(typ string, body []byte) bool {
		if typ == "meta" && len(body) > 4 {
			meta = body[4:]
			return false
		}
		return true
	})
	if meta == nil {
		return nil, nil
	}

	var iinf, iloc, iprp []byte
	eachBox(meta, func(typ string, body []byte) bool {
		switch typ {
		case "iinf":
			iinf = body
		case "iloc":
			iloc = body
		case "iprp":
			iprp = body
		}
		return true
	})

	if id, ok := exifItemID(iinf); ok {
		if payload := itemData(iloc, id, data); len(payload) > 4 {
			off := int(binary.BigEndian.Uint32(payload))
			if 4+off < len(payload) {
				exif = bytes.Clone(payload[4+off:])
				// Avkodaren har redan roterat pixlarna, så nollställ orienteringen
				// för att bilden inte ska roteras en gång till.
				if !resetOrientation(exif) {
					exif = nil
				}
			}
		}
	}

	eachBox(iprp, func(typ string, body []byte) bool {
		if typ != "ipco" {
			return true
		}
		eachBox(body, func(typ string, body []byte) bool {
			if typ == "colr" && len(body) > 4 {
				if kind := string(body[:4]); kind == "prof" || kind == "rICC" {
					icc = bytes.Clone(body[4:])
					return false
				}
			}
			return true
		})
		return false
	})
	return exif, icc
}

// eachBox går igenom ISOBMFF-boxar i b och anropar fn tills den returnerar false.
func eachBox(b []byte, fn func(typ string, body []byte) bool) {
	for len(b) >= 8 {
		size := uint64(binary.BigEndian.Uint32(b))
		typ := string(b[4:8])
		hdr := uint64(8)
		switch size {
		case 0:
			size = uint64(len(b))
		case 1:
			if len(b) < 16 {
				return
			}
			size = binary.BigEndian.Uint64(b[8:])
			hdr = 16
		}
		if size < hdr || size > uint64(len(b)) {
			return
		}
		if !fn(typ, b[hdr:size]) {
			return
		}
		b = b[size:]
	}
}

func exifItemID(iinf []byte) (uint32, bool) {
	if len(iinf) < 6 {
		return 0, false
	}
	entries := iinf[6:]
	if iinf[0] != 0 {
		entries = iinf[8:]
	}
	var id uint32
	found := false
	eachBox(entries, func(typ string, body []byte) bool {
		if typ != "infe" || len(body) < 4 {
			return true
		}
		switch v := body[0]; {
		case v == 2 && len(body) >= 12:
			if string(body[8:12]) == "Exif" {
				id, found = uint32(binary.BigEndian.Uint16(body[4:])), true
			}
		case v == 3 && len(body) >= 14:
			if string(body[10:14]) == "Exif" {
				id, found = binary.BigEndian.Uint32(body[4:]), true
			}
		}
		return !found
	})
	return id, found
}

// itemData läser ett items data enligt iloc (endast construction_method 0, dvs. filoffset).
func itemData(iloc []byte, want uint32, file []byte) []byte {
	r := &reader{b: iloc}
	version := r.u8()
	r.skip(3)
	offSize, lenSize := r.nibbles()
	baseSize, idxSize := r.nibbles()
	if version == 0 {
		idxSize = 0
	}
	var count uint32
	if version < 2 {
		count = uint32(r.n(2))
	} else {
		count = uint32(r.n(4))
	}

	for i := uint32(0); i < count && !r.bad; i++ {
		var id uint32
		if version < 2 {
			id = uint32(r.n(2))
		} else {
			id = uint32(r.n(4))
		}
		method := 0
		if version == 1 || version == 2 {
			method = int(r.n(2) & 0xF)
		}
		r.skip(2) // data_reference_index
		base := r.n(baseSize)
		extents := int(r.n(2))

		var out []byte
		for e := 0; e < extents && !r.bad; e++ {
			r.skip(idxSize)
			off := base + r.n(offSize)
			length := r.n(lenSize)
			if id == want && method == 0 && off+length <= uint64(len(file)) {
				out = append(out, file[off:off+length]...)
			}
		}
		if id == want {
			return out
		}
	}
	return nil
}

// resetOrientation sätter EXIF-taggen Orientation (0x0112) i IFD0 till 1.
// Returnerar false om TIFF-datan inte ser giltig ut.
func resetOrientation(tiff []byte) bool {
	if len(tiff) < 8 {
		return false
	}
	var bo binary.ByteOrder
	switch string(tiff[:4]) {
	case "II*\x00":
		bo = binary.LittleEndian
	case "MM\x00*":
		bo = binary.BigEndian
	default:
		return false
	}
	ifd := int(bo.Uint32(tiff[4:]))
	if ifd+2 > len(tiff) {
		return true
	}
	n := int(bo.Uint16(tiff[ifd:]))
	for i := 0; i < n; i++ {
		e := ifd + 2 + i*12
		if e+12 > len(tiff) {
			break
		}
		if bo.Uint16(tiff[e:]) == 0x0112 && bo.Uint16(tiff[e+2:]) == 3 {
			bo.PutUint16(tiff[e+8:], 1)
		}
	}
	return true
}

type reader struct {
	b   []byte
	bad bool
}

func (r *reader) skip(n int) {
	if n > len(r.b) {
		r.bad, r.b = true, nil
		return
	}
	r.b = r.b[n:]
}

func (r *reader) u8() byte { return byte(r.n(1)) }

func (r *reader) nibbles() (int, int) {
	v := r.u8()
	return int(v >> 4), int(v & 0xF)
}

// n läser ett big-endian heltal på size byte (0, 1, 2, 4 eller 8).
func (r *reader) n(size int) uint64 {
	if size > len(r.b) {
		r.bad, r.b = true, nil
		return 0
	}
	var v uint64
	for _, c := range r.b[:size] {
		v = v<<8 | uint64(c)
	}
	r.b = r.b[size:]
	return v
}
