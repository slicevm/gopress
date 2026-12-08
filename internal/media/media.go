package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gopress/gopress/internal/content"
	"github.com/gopress/gopress/internal/query"
	"github.com/gopress/gopress/internal/security"
)

const MaxUploadBytes = 10 << 20 // 10 MB

var (
	ErrUnsupportedMIME = errors.New("media: unsupported or unsafe MIME type (blocked by security policy)")
	ErrFileTooLarge    = errors.New("media: file exceeds maximum 10MB upload limit")
)

// AllowedMIMEs strictly allowlists safe web media types (blocks PHP, HTML, JS, SVG XSS polyglots).
var AllowedMIMEs = map[string]string{
	"image/jpeg":      ".jpg",
	"image/png":       ".png",
	"image/gif":       ".gif",
	"image/webp":      ".webp",
	"application/pdf": ".pdf",
}

// Item represents a WordPress Media Library attachment (post_type='attachment').
type Item struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Filename string `json:"filename"`
	URL      string `json:"url"`
	MIME     string `json:"mime_type"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
	Date     string `json:"date"`
	AltText  string `json:"alt_text"`
}

// Service handles secure WordPress media uploads, MIME magic-byte inspection, and attachment metadata.
type Service struct {
	repo       *query.Repo
	uploadsDir string
	siteURL    string
}

// NewService creates a Media service storing uploads under uploadsDir (e.g. reference/wordpress/wp-content/uploads).
func NewService(repo *query.Repo, uploadsDir, siteURL string) *Service {
	return &Service{
		repo:       repo,
		uploadsDir: uploadsDir,
		siteURL:    strings.TrimRight(siteURL, "/"),
	}
}

// HandleUpload validates magic bytes, stores the file safely under YYYY/MM/, generates a thumbnail for images,
// and creates a native WordPress attachment post + _wp_attachment_metadata row.
func (s *Service) HandleUpload(ctx context.Context, authorID int64, origName string, r io.Reader) (*Item, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxUploadBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxUploadBytes {
		return nil, ErrFileTooLarge
	}

	// Security: detect true MIME via content magic bytes (never trust client Content-Type or extension!)
	detected := http.DetectContentType(data)
	if idx := strings.IndexByte(detected, ';'); idx >= 0 {
		detected = strings.TrimSpace(detected[:idx])
	}
	ext, ok := AllowedMIMEs[detected]
	if !ok {
		return nil, fmt.Errorf("%w: detected %q", ErrUnsupportedMIME, detected)
	}

	// Sanitize base filename
	base := strings.TrimSuffix(filepath.Base(origName), filepath.Ext(origName))
	cleanSlug := content.SanitizeTitle(base)
	if cleanSlug == "" {
		cleanSlug = fmt.Sprintf("upload-%d", time.Now().Unix())
	}
	now := time.Now().UTC()
	relDir := fmt.Sprintf("%04d/%02d", now.Year(), int(now.Month()))
	fileName := fmt.Sprintf("%s-%d%s", cleanSlug, now.Unix()%100000, ext)
	relPath := relDir + "/" + fileName

	absPath, err := security.SafeJoin(s.uploadsDir, relPath)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(absPath, data, 0o644); err != nil {
		return nil, err
	}

	width, height := 0, 0
	if strings.HasPrefix(detected, "image/") {
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
			width, height = cfg.Width, cfg.Height
		}
		// Generate 300px wide thumbnail for JPEG/PNG
		_ = generateThumb(data, detected, absPath)
	}

	publicURL := fmt.Sprintf("%s/wp-content/uploads/%s", s.siteURL, relPath)
	title := strings.TrimSpace(base)
	if title == "" {
		title = fileName
	}

	postID, err := s.repo.InsertPost(ctx, query.Post{
		PostAuthor:   authorID,
		PostTitle:    title,
		PostName:     cleanSlug,
		PostStatus:   "inherit",
		PostType:     "attachment",
		PostMimeType: detected,
		GUID:         publicURL,
	})
	if err != nil {
		return nil, err
	}

	_ = s.repo.UpdatePostMeta(ctx, postID, "_wp_attached_file", relPath)
	_ = s.repo.UpdatePostMeta(ctx, postID, "_wp_attachment_metadata", map[string]any{
		"width":  width,
		"height": height,
		"file":   relPath,
	})

	return &Item{
		ID:       postID,
		Title:    title,
		Filename: fileName,
		URL:      publicURL,
		MIME:     detected,
		Width:    width,
		Height:   height,
		Date:     now.Format("2006-01-02 15:04:05"),
	}, nil
}

// List returns uploaded Media Library items from wp_posts (post_type='attachment').
func (s *Service) List(ctx context.Context, limit int) ([]Item, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	q, err := s.repo.Execute(ctx, query.QueryArgs{
		PostType:     []string{"attachment"},
		PostStatus:   []string{"inherit", "publish"},
		PostsPerPage: limit,
	}, nil, false)
	if err != nil {
		return nil, err
	}
	items := make([]Item, 0, len(q.Posts))
	for _, p := range q.Posts {
		alt, _ := s.repo.GetPostMeta(ctx, p.ID, "_wp_attachment_image_alt", true)
		rel, _ := s.repo.GetPostMeta(ctx, p.ID, "_wp_attached_file", true)
		url := p.GUID
		if relStr := fmt.Sprint(rel); relStr != "" && relStr != "<nil>" {
			url = fmt.Sprintf("%s/wp-content/uploads/%s", s.siteURL, strings.TrimLeft(relStr, "/"))
		}
		items = append(items, Item{
			ID:       p.ID,
			Title:    p.PostTitle,
			Filename: filepath.Base(url),
			URL:      url,
			MIME:     p.PostMimeType,
			Date:     p.PostDate,
			AltText:  fmt.Sprint(alt),
		})
	}
	return items, nil
}

func generateThumb(data []byte, mime, origAbs string) error {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return err
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 300 || h <= 0 {
		return nil
	}
	newW := 300
	newH := h * newW / w
	dst := image.NewRGBA(image.Rect(0, 0, newW, newH))
	// Fast nearest-neighbor downscale (zero external dependencies)
	for y := 0; y < newH; y++ {
		sy := bounds.Min.Y + y*h/newH
		for x := 0; x < newW; x++ {
			sx := bounds.Min.X + x*w/newW
			dst.Set(x, y, img.At(sx, sy))
		}
	}
	ext := filepath.Ext(origAbs)
	thumbPath := strings.TrimSuffix(origAbs, ext) + "-300x" + fmt.Sprintf("%d", newH) + ext
	f, err := os.Create(thumbPath)
	if err != nil {
		return err
	}
	defer f.Close()
	if mime == "image/png" {
		return png.Encode(f, dst)
	}
	return jpeg.Encode(f, dst, &jpeg.Options{Quality: 85})
}
