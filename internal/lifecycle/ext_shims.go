package lifecycle

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/gopress/gopress/internal/security"
)

const (
	maxZipArchiveBytes = 20 << 20 // 20 MB cap
	maxZipEntries      = 500
	maxGDImageDim      = 8192
)

// PHP IMAGETYPE_* constants
const (
	phpImageTypeGIF  = 1
	phpImageTypeJPEG = 2
	phpImageTypePNG  = 3
	phpImageTypeWEBP = 18
)

func intArg(p map[string]any, key string, def int) int {
	if p == nil {
		return def
	}
	switch v := p[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	}
	return def
}

// resolveSafeContentPath maps a virtual WordPress path (/var/www/html/wp-content/..., wp-content/..., or uploads-relative)
// strictly inside e.Cfg.ContentDir (for reads) or e.Cfg.ContentDir/uploads (for writes).
func (e *Engine) resolveSafeContentPath(rawPath string, writeOnlyUploads bool) (string, error) {
	if e.Cfg.ContentDir == "" {
		return "", fmt.Errorf("content dir not configured")
	}
	norm := strings.ReplaceAll(strings.TrimSpace(rawPath), `\`, "/")
	norm = strings.TrimPrefix(norm, "/var/www/html/")
	norm = strings.TrimPrefix(norm, "/")
	if writeOnlyUploads {
		if strings.HasPrefix(norm, "wp-content/uploads/") {
			norm = strings.TrimPrefix(norm, "wp-content/uploads/")
		} else if strings.HasPrefix(norm, "uploads/") {
			norm = strings.TrimPrefix(norm, "uploads/")
		}
		return security.SafeJoin(filepath.Join(e.Cfg.ContentDir, "uploads"), norm)
	}
	if strings.HasPrefix(norm, "wp-content/") {
		norm = strings.TrimPrefix(norm, "wp-content/")
	}
	return security.SafeJoin(e.Cfg.ContentDir, norm)
}

func isAllowedExtractedExt(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".json", ".css", ".js", ".svg", ".txt", ".xml", ".html", ".htm", ".md", ".csv",
		".png", ".jpg", ".jpeg", ".gif", ".webp", ".woff", ".woff2", ".ttf", ".otf", ".eot",
		".map", ".yml", ".yaml", ".pot", ".po", ".mo":
		return true
	}
	return false
}

func (e *Engine) handleZipInspect(p map[string]any) HostCallResponse {
	raw, err := e.readZipSourceBytes(p)
	if err != nil {
		return HostCallResponse{OK: false, Error: err.Error()}
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return HostCallResponse{OK: false, Error: "invalid zip archive: " + err.Error()}
	}
	entries := make([]map[string]any, 0, len(zr.File))
	for i, f := range zr.File {
		if i >= maxZipEntries {
			break
		}
		entries = append(entries, map[string]any{
			"index":           i,
			"name":            f.Name,
			"size":            int64(f.UncompressedSize64),
			"compressed_size": int64(f.CompressedSize64),
			"crc":             int64(f.CRC32),
			"mtime":           f.Modified.Unix(),
			"is_dir":          f.FileInfo().IsDir(),
		})
	}
	return HostCallResponse{OK: true, Data: map[string]any{"entries": entries, "num_files": len(entries)}}
}

func (e *Engine) handleZipReadEntry(p map[string]any) HostCallResponse {
	raw, err := e.readZipSourceBytes(p)
	if err != nil {
		return HostCallResponse{OK: false, Error: err.Error()}
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return HostCallResponse{OK: false, Error: "invalid zip archive: " + err.Error()}
	}
	targetName := strArg(p, "name")
	targetIdx := intArg(p, "index", -1)
	var chosen *zip.File
	for i, f := range zr.File {
		if targetName != "" && f.Name == targetName {
			chosen = f
			break
		}
		if targetName == "" && targetIdx == i {
			chosen = f
			break
		}
	}
	if chosen == nil {
		return HostCallResponse{OK: false, Error: "zip entry not found"}
	}
	if chosen.UncompressedSize64 > maxZipArchiveBytes {
		return HostCallResponse{OK: false, Error: "zip entry exceeds 20MB cap"}
	}
	rc, err := chosen.Open()
	if err != nil {
		return HostCallResponse{OK: false, Error: err.Error()}
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxZipArchiveBytes+1))
	if err != nil {
		return HostCallResponse{OK: false, Error: err.Error()}
	}
	if len(data) > maxZipArchiveBytes {
		return HostCallResponse{OK: false, Error: "zip entry exceeds 20MB cap"}
	}
	return HostCallResponse{OK: true, Data: map[string]any{
		"name":        chosen.Name,
		"content_b64": base64.StdEncoding.EncodeToString(data),
		"size":        len(data),
	}}
}

func (e *Engine) handleZipCreate(p map[string]any) HostCallResponse {
	rawEntries, _ := p["entries"].([]any)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	var totalBytes int64
	for i, item := range rawEntries {
		if i >= maxZipEntries {
			break
		}
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name := strings.TrimPrefix(strings.ReplaceAll(strArg(m, "name"), `\`, "/"), "/")
		if name == "" || strings.Contains(name, "..") {
			continue
		}
		if isDir, _ := m["is_dir"].(bool); isDir || strings.HasSuffix(name, "/") {
			if !strings.HasSuffix(name, "/") {
				name += "/"
			}
			if _, err := zw.Create(name); err != nil {
				_ = zw.Close()
				return HostCallResponse{OK: false, Error: err.Error()}
			}
			continue
		}
		var data []byte
		if b64 := strArg(m, "content_b64"); b64 != "" {
			var err error
			data, err = base64.StdEncoding.DecodeString(b64)
			if err != nil {
				_ = zw.Close()
				return HostCallResponse{OK: false, Error: "invalid base64 entry: " + err.Error()}
			}
		} else {
			data = []byte(strArg(m, "content"))
		}
		totalBytes += int64(len(data))
		if totalBytes > maxZipArchiveBytes {
			_ = zw.Close()
			return HostCallResponse{OK: false, Error: "zip archive exceeds 20MB cap"}
		}
		w, err := zw.Create(name)
		if err != nil {
			_ = zw.Close()
			return HostCallResponse{OK: false, Error: err.Error()}
		}
		if _, err := w.Write(data); err != nil {
			_ = zw.Close()
			return HostCallResponse{OK: false, Error: err.Error()}
		}
	}
	if err := zw.Close(); err != nil {
		return HostCallResponse{OK: false, Error: err.Error()}
	}
	outBytes := buf.Bytes()
	if outPath := strArg(p, "path"); outPath != "" {
		if strings.ToLower(filepath.Ext(outPath)) != ".zip" {
			return HostCallResponse{OK: false, Error: "ocap denied: zip output must end in .zip"}
		}
		dst, err := e.resolveSafeContentPath(outPath, true)
		if err != nil {
			return HostCallResponse{OK: false, Error: "ocap denied: invalid zip output path"}
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return HostCallResponse{OK: false, Error: err.Error()}
		}
		if err := os.WriteFile(dst, outBytes, 0o644); err != nil {
			return HostCallResponse{OK: false, Error: err.Error()}
		}
	}
	return HostCallResponse{OK: true, Data: map[string]any{
		"size":        len(outBytes),
		"content_b64": base64.StdEncoding.EncodeToString(outBytes),
	}}
}

func (e *Engine) handleZipExtract(p map[string]any) HostCallResponse {
	raw, err := e.readZipSourceBytes(p)
	if err != nil {
		return HostCallResponse{OK: false, Error: err.Error()}
	}
	destDir, err := e.resolveSafeContentPath(strArg(p, "dest"), true)
	if err != nil {
		return HostCallResponse{OK: false, Error: "ocap denied: invalid extract destination"}
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return HostCallResponse{OK: false, Error: "invalid zip archive: " + err.Error()}
	}
	onlySet := map[string]bool{}
	if only, ok := p["entries"].([]any); ok {
		for _, v := range only {
			onlySet[fmt.Sprint(v)] = true
		}
	}
	var totalBytes int64
	extracted := 0
	for i, f := range zr.File {
		if i >= maxZipEntries {
			break
		}
		if len(onlySet) > 0 && !onlySet[f.Name] {
			continue
		}
		cleanRel := strings.TrimPrefix(strings.ReplaceAll(f.Name, `\`, "/"), "/")
		if cleanRel == "" || strings.Contains(cleanRel, "..") {
			continue
		}
		dst, err := security.SafeJoin(destDir, cleanRel)
		if err != nil {
			return HostCallResponse{OK: false, Error: "ocap denied: zip slip path rejected: " + f.Name}
		}
		if f.FileInfo().IsDir() || strings.HasSuffix(cleanRel, "/") {
			_ = os.MkdirAll(dst, 0o755)
			continue
		}
		if !isAllowedExtractedExt(cleanRel) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return HostCallResponse{OK: false, Error: err.Error()}
		}
		data, err := io.ReadAll(io.LimitReader(rc, maxZipArchiveBytes-totalBytes+1))
		_ = rc.Close()
		if err != nil {
			return HostCallResponse{OK: false, Error: err.Error()}
		}
		totalBytes += int64(len(data))
		if totalBytes > maxZipArchiveBytes {
			return HostCallResponse{OK: false, Error: "ocap denied: extracted zip exceeds 20MB cap"}
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return HostCallResponse{OK: false, Error: err.Error()}
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return HostCallResponse{OK: false, Error: err.Error()}
		}
		extracted++
	}
	return HostCallResponse{OK: true, Data: map[string]any{"extracted": extracted, "bytes": totalBytes}}
}

func (e *Engine) readZipSourceBytes(p map[string]any) ([]byte, error) {
	if b64 := strArg(p, "content_b64"); b64 != "" {
		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, fmt.Errorf("invalid base64 zip: %w", err)
		}
		if len(raw) > maxZipArchiveBytes {
			return nil, fmt.Errorf("zip exceeds 20MB cap")
		}
		return raw, nil
	}
	path := strArg(p, "path")
	if path == "" {
		return nil, fmt.Errorf("missing zip path or content")
	}
	dst, err := e.resolveSafeContentPath(path, false)
	if err != nil {
		return nil, fmt.Errorf("ocap denied: invalid zip path")
	}
	raw, err := os.ReadFile(dst)
	if err != nil {
		return nil, err
	}
	if len(raw) > maxZipArchiveBytes {
		return nil, fmt.Errorf("zip exceeds 20MB cap")
	}
	return raw, nil
}

// --- Native Go GD Image Host Bridge (stdlib image/*, zero CGO) ---

func detectWebPSize(raw []byte) (w, h int, ok bool) {
	if len(raw) < 30 || string(raw[0:4]) != "RIFF" || string(raw[8:12]) != "WEBP" {
		return 0, 0, false
	}
	chunk := string(raw[12:16])
	switch chunk {
	case "VP8 " :
		if len(raw) >= 30 && raw[23] == 0x9d && raw[24] == 0x01 && raw[25] == 0x2a {
			w = int(raw[26]) | (int(raw[27]&0x3f) << 8)
			h = int(raw[28]) | (int(raw[29]&0x3f) << 8)
			return w, h, w > 0 && h > 0
		}
	case "VP8L":
		if len(raw) >= 25 && raw[20] == 0x2f {
			bits := uint32(raw[21]) | (uint32(raw[22]) << 8) | (uint32(raw[23]) << 16) | (uint32(raw[24]) << 24)
			w = int(bits&0x3fff) + 1
			h = int((bits>>14)&0x3fff) + 1
			return w, h, w > 0 && h > 0
		}
	case "VP8X":
		if len(raw) >= 30 {
			w = int(raw[24]) | (int(raw[25]) << 8) | (int(raw[26]) << 16) + 1
			h = int(raw[27]) | (int(raw[28]) << 8) | (int(raw[29]) << 16) + 1
			return w, h, w > 0 && h > 0
		}
	}
	return 0, 0, false
}

func (e *Engine) readImageSourceBytes(p map[string]any) ([]byte, error) {
	if b64 := strArg(p, "content_b64"); b64 != "" {
		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, fmt.Errorf("invalid base64 image: %w", err)
		}
		if len(raw) > maxZipArchiveBytes {
			return nil, fmt.Errorf("image exceeds 20MB cap")
		}
		return raw, nil
	}
	path := strArg(p, "path")
	if path == "" {
		return nil, fmt.Errorf("missing image path or content")
	}
	dst, err := e.resolveSafeContentPath(path, false)
	if err != nil {
		return nil, fmt.Errorf("ocap denied: invalid image path")
	}
	raw, err := os.ReadFile(dst)
	if err != nil {
		return nil, err
	}
	return raw, nil
}

func (e *Engine) handleGDInspect(p map[string]any) HostCallResponse {
	raw, err := e.readImageSourceBytes(p)
	if err != nil {
		return HostCallResponse{OK: false, Error: err.Error()}
	}
	if w, h, ok := detectWebPSize(raw); ok {
		return HostCallResponse{OK: true, Data: map[string]any{
			"width": w, "height": h, "type": phpImageTypeWEBP, "mime": "image/webp", "bits": 8, "channels": 4,
		}}
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return HostCallResponse{OK: false, Error: "unsupported image format: " + err.Error()}
	}
	imgType := phpImageTypePNG
	mime := "image/png"
	channels := 4
	switch format {
	case "jpeg":
		imgType = phpImageTypeJPEG
		mime = "image/jpeg"
		channels = 3
	case "gif":
		imgType = phpImageTypeGIF
		mime = "image/gif"
		channels = 3
	case "png":
		imgType = phpImageTypePNG
		mime = "image/png"
		channels = 4
	}
	return HostCallResponse{OK: true, Data: map[string]any{
		"width":    cfg.Width,
		"height":   cfg.Height,
		"type":     imgType,
		"mime":     mime,
		"bits":     8,
		"channels": channels,
	}}
}

func (e *Engine) handleGDTransform(p map[string]any) HostCallResponse {
	var img image.Image
	if strArg(p, "content_b64") != "" || strArg(p, "path") != "" {
		raw, err := e.readImageSourceBytes(p)
		if err != nil {
			return HostCallResponse{OK: false, Error: err.Error()}
		}
		img, _, err = image.Decode(bytes.NewReader(raw))
		if err != nil {
			return HostCallResponse{OK: false, Error: "decode image: " + err.Error()}
		}
	} else {
		w := intArg(p, "width", 1)
		h := intArg(p, "height", 1)
		if w < 1 || h < 1 || w > maxGDImageDim || h > maxGDImageDim {
			return HostCallResponse{OK: false, Error: "invalid image dimensions"}
		}
		rgba := image.NewRGBA(image.Rect(0, 0, w, h))
		if fill, ok := p["fill"].(map[string]any); ok {
			c := color.RGBA{
				R: uint8(intArg(fill, "r", 0)),
				G: uint8(intArg(fill, "g", 0)),
				B: uint8(intArg(fill, "b", 0)),
				A: uint8(intArg(fill, "a", 255)),
			}
			draw.Draw(rgba, rgba.Bounds(), &image.Uniform{C: c}, image.Point{}, draw.Src)
		}
		img = rgba
	}

	// Optional crop before resize
	if crop, ok := p["crop"].(map[string]any); ok {
		b := img.Bounds()
		x := intArg(crop, "x", 0)
		y := intArg(crop, "y", 0)
		cw := intArg(crop, "width", b.Dx())
		ch := intArg(crop, "height", b.Dy())
		if cw > 0 && ch > 0 && cw <= maxGDImageDim && ch <= maxGDImageDim {
			dst := image.NewRGBA(image.Rect(0, 0, cw, ch))
			draw.Draw(dst, dst.Bounds(), img, image.Pt(b.Min.X+x, b.Min.Y+y), draw.Src)
			img = dst
		}
	}

	// Optional high-quality bilinear resize
	if resize, ok := p["resize"].(map[string]any); ok {
		dw := intArg(resize, "width", 0)
		dh := intArg(resize, "height", 0)
		if dw > 0 && dh > 0 && dw <= maxGDImageDim && dh <= maxGDImageDim {
			img = resampleBilinear(img, dw, dh)
		}
	}

	outFmt := strings.ToLower(strArg(p, "format"))
	if outFmt == "" {
		outFmt = "png"
	}
	quality := intArg(p, "quality", 85)
	if quality < 1 || quality > 100 {
		quality = 85
	}

	var out bytes.Buffer
	switch outFmt {
	case "jpg", "jpeg":
		if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: quality}); err != nil {
			return HostCallResponse{OK: false, Error: err.Error()}
		}
	case "gif":
		if err := gif.Encode(&out, img, nil); err != nil {
			return HostCallResponse{OK: false, Error: err.Error()}
		}
	default:
		if err := png.Encode(&out, img); err != nil {
			return HostCallResponse{OK: false, Error: err.Error()}
		}
	}

	outBytes := out.Bytes()
	if outPath := strArg(p, "out_path"); outPath != "" {
		ext := strings.ToLower(filepath.Ext(outPath))
		if ext != ".png" && ext != ".jpg" && ext != ".jpeg" && ext != ".gif" {
			return HostCallResponse{OK: false, Error: "ocap denied: disallowed image output extension " + ext}
		}
		dst, err := e.resolveSafeContentPath(outPath, true)
		if err != nil {
			return HostCallResponse{OK: false, Error: "ocap denied: invalid image output path"}
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return HostCallResponse{OK: false, Error: err.Error()}
		}
		if err := os.WriteFile(dst, outBytes, 0o644); err != nil {
			return HostCallResponse{OK: false, Error: err.Error()}
		}
	}
	b := img.Bounds()
	return HostCallResponse{OK: true, Data: map[string]any{
		"width":       b.Dx(),
		"height":      b.Dy(),
		"size":        len(outBytes),
		"content_b64": base64.StdEncoding.EncodeToString(outBytes),
	}}
}

func resampleBilinear(src image.Image, dstW, dstH int) *image.RGBA {
	sb := src.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	if srcW <= 0 || srcH <= 0 || dstW <= 0 || dstH <= 0 {
		return dst
	}
	xRatio := float64(srcW) / float64(dstW)
	yRatio := float64(srcH) / float64(dstH)
	for dy := 0; dy < dstH; dy++ {
		sy := (float64(dy)+0.5)*yRatio - 0.5
		y0 := int(math.Floor(sy))
		y1 := y0 + 1
		wy := sy - float64(y0)
		if y0 < 0 {
			y0 = 0
		}
		if y1 >= srcH {
			y1 = srcH - 1
		}
		for dx := 0; dx < dstW; dx++ {
			sx := (float64(dx)+0.5)*xRatio - 0.5
			x0 := int(math.Floor(sx))
			x1 := x0 + 1
			wx := sx - float64(x0)
			if x0 < 0 {
				x0 = 0
			}
			if x1 >= srcW {
				x1 = srcW - 1
			}
			r00, g00, b00, a00 := src.At(sb.Min.X+x0, sb.Min.Y+y0).RGBA()
			r10, g10, b10, a10 := src.At(sb.Min.X+x1, sb.Min.Y+y0).RGBA()
			r01, g01, b01, a01 := src.At(sb.Min.X+x0, sb.Min.Y+y1).RGBA()
			r11, g11, b11, a11 := src.At(sb.Min.X+x1, sb.Min.Y+y1).RGBA()
			blend := func(v00, v10, v01, v11 uint32) uint8 {
				top := float64(v00)*(1-wx) + float64(v10)*wx
				bot := float64(v01)*(1-wx) + float64(v11)*wx
				v := (top*(1-wy) + bot*wy) / 257.0
				if v < 0 {
					return 0
				}
				if v > 255 {
					return 255
				}
				return uint8(math.Round(v))
			}
			dst.SetRGBA(dx, dy, color.RGBA{
				R: blend(r00, r10, r01, r11),
				G: blend(g00, g10, g01, g11),
				B: blend(b00, b10, b01, b11),
				A: blend(a00, a10, a01, a11),
			})
		}
	}
	return dst
}
