package content

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"sync"
)

// Block represents a parsed WordPress Gutenberg block (matching WP_Block_Parser_Block).
type Block struct {
	BlockName    string         `json:"blockName"`
	Attrs        map[string]any `json:"attrs"`
	InnerBlocks  []Block        `json:"innerBlocks"`
	InnerHTML    string         `json:"innerHTML"`
	InnerContent []string       `json:"innerContent"`
}

// BlockRenderFunc renders a dynamic block (equivalent to register_block_type render_callback).
type BlockRenderFunc func(ctx context.Context, attrs map[string]any, innerHTML string, block Block) (string, error)

// BlockRegistry holds dynamic Gutenberg block renderers.
type BlockRegistry struct {
	mu               sync.RWMutex
	renderers        map[string]BlockRenderFunc
	PostRenderFilter func(ctx context.Context, blockName, html string, block Block) string
}

// NewBlockRegistry creates a BlockRegistry.
func NewBlockRegistry() *BlockRegistry {
	return &BlockRegistry{renderers: make(map[string]BlockRenderFunc)}
}

// Register registers a block render callback (e.g., "core/template-part", "contact-form-7/contact-form-selector").
func (r *BlockRegistry) Register(name string, fn BlockRenderFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.renderers[name] = fn
}

var blockTokenRe = regexp.MustCompile(`<!--\s+(/)?wp:([a-z][a-z0-9_-]*(?:/[a-z][a-z0-9_-]*)?)\s+(?:(\{.*?\})\s+)?(/)?-->`)

// ParseBlocks parses WordPress Gutenberg block comments into a nested Block tree.
func ParseBlocks(src string) []Block {
	if !strings.Contains(src, "<!-- wp:") {
		if strings.TrimSpace(src) == "" {
			return nil
		}
		return []Block{{InnerHTML: src, InnerContent: []string{src}}}
	}

	type frame struct {
		block Block
		start int
	}

	var root []Block
	var stack []frame
	pos := 0

	appendFreeform := func(chunk string) {
		if chunk == "" {
			return
		}
		if len(stack) == 0 {
			if strings.TrimSpace(chunk) != "" {
				root = append(root, Block{InnerHTML: chunk, InnerContent: []string{chunk}})
			}
		} else {
			top := &stack[len(stack)-1]
			top.block.InnerHTML += chunk
			top.block.InnerContent = append(top.block.InnerContent, chunk)
		}
	}

	for pos < len(src) {
		loc := blockTokenRe.FindStringSubmatchIndex(src[pos:])
		if loc == nil {
			appendFreeform(src[pos:])
			break
		}
		mStart := pos + loc[0]
		mEnd := pos + loc[1]
		appendFreeform(src[pos:mStart])

		isClose := loc[2] != -1 && src[pos+loc[2]:pos+loc[3]] == "/"
		name := src[pos+loc[4] : pos+loc[5]]
		if !strings.Contains(name, "/") {
			name = "core/" + name
		}
		var attrs map[string]any
		if loc[6] != -1 {
			_ = json.Unmarshal([]byte(src[pos+loc[6]:pos+loc[7]]), &attrs)
		}
		isSelfClose := loc[8] != -1 && src[pos+loc[8]:pos+loc[9]] == "/"

		if isClose {
			if len(stack) > 0 {
				done := stack[len(stack)-1].block
				stack = stack[:len(stack)-1]
				if len(stack) == 0 {
					root = append(root, done)
				} else {
					parent := &stack[len(stack)-1]
					parent.block.InnerBlocks = append(parent.block.InnerBlocks, done)
					parent.block.InnerContent = append(parent.block.InnerContent, "")
				}
			}
		} else if isSelfClose {
			b := Block{BlockName: name, Attrs: attrs}
			if len(stack) == 0 {
				root = append(root, b)
			} else {
				parent := &stack[len(stack)-1]
				parent.block.InnerBlocks = append(parent.block.InnerBlocks, b)
				parent.block.InnerContent = append(parent.block.InnerContent, "")
			}
		} else {
			stack = append(stack, frame{
				block: Block{BlockName: name, Attrs: attrs},
				start: mEnd,
			})
		}
		pos = mEnd
	}

	// Flush any unclosed blocks gracefully
	for len(stack) > 0 {
		done := stack[len(stack)-1].block
		stack = stack[:len(stack)-1]
		if len(stack) == 0 {
			root = append(root, done)
		} else {
			stack[len(stack)-1].block.InnerBlocks = append(stack[len(stack)-1].block.InnerBlocks, done)
		}
	}
	return root
}

// DoBlocks renders all Gutenberg blocks in src (matching WordPress do_blocks()).
func (r *BlockRegistry) DoBlocks(ctx context.Context, src string) (string, error) {
	if !strings.Contains(src, "<!-- wp:") {
		return src, nil
	}
	blocks := ParseBlocks(src)
	var out strings.Builder
	for _, b := range blocks {
		rendered, err := r.RenderBlock(ctx, b)
		if err != nil {
			return "", err
		}
		out.WriteString(rendered)
	}
	return out.String(), nil
}

// RenderBlock renders a single parsed Block recursively.
func (r *BlockRegistry) RenderBlock(ctx context.Context, b Block) (string, error) {
	var inner strings.Builder
	childIdx := 0
	for _, chunk := range b.InnerContent {
		if chunk == "" && childIdx < len(b.InnerBlocks) {
			rendered, err := r.RenderBlock(ctx, b.InnerBlocks[childIdx])
			if err != nil {
				return "", err
			}
			inner.WriteString(rendered)
			childIdx++
		} else {
			inner.WriteString(chunk)
		}
	}
	innerStr := inner.String()
	if innerStr == "" && b.InnerHTML != "" {
		innerStr = b.InnerHTML
	}

	outHTML := innerStr
	if b.BlockName != "" {
		r.mu.RLock()
		fn := r.renderers[b.BlockName]
		postFilter := r.PostRenderFilter
		r.mu.RUnlock()
		if fn != nil {
			var err error
			outHTML, err = fn(ctx, b.Attrs, innerStr, b)
			if err != nil {
				return "", err
			}
		}
		if postFilter != nil {
			outHTML = postFilter(ctx, b.BlockName, outHTML, b)
		}
	}
	return outHTML, nil
}
