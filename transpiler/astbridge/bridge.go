package astbridge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

// Node is a JSON-decoded PHP AST node emitted by nikic/PHP-Parser v5 (with NameResolver applied).
type Node map[string]any

// NodeType returns the nikic/PHP-Parser nodeType string (e.g. "Stmt_Function", "Expr_FuncCall").
func (n Node) Type() string {
	if n == nil {
		return ""
	}
	s, _ := n["nodeType"].(string)
	return s
}

// FileAST represents the parsed AST of a single PHP source file.
type FileAST struct {
	Path   string   `json:"path"`
	SHA256 string   `json:"sha256"`
	Stmts  []Node   `json:"stmts"`
	Errors []string `json:"errors"`
}

// DumpOutput is the canonical JSON output from tools/php-ast-dump/bin/ast-dump.php.
type DumpOutput struct {
	Parser    string    `json:"parser"`
	FileCount int       `json:"fileCount"`
	Files     []FileAST `json:"files"`
}

// Parser is the swappable PHP AST parser interface (currently nikic/PHP-Parser v5; extensible to VKCOM/Mago).
type Parser interface {
	ParsePath(ctx context.Context, targetPath, rootDir string) (*DumpOutput, error)
	ParseSource(ctx context.Context, virtualName, phpCode string) (*FileAST, error)
}

// NikicParser invokes tools/php-ast-dump/bin/ast-dump.php using local PHP 8.4 + nikic/PHP-Parser v5.
type NikicParser struct {
	PHPBin     string
	ScriptPath string
}

// NewNikicParser locates tools/php-ast-dump/bin/ast-dump.php relative to repoRoot.
func NewNikicParser(repoRoot string) *NikicParser {
	return &NikicParser{
		PHPBin:     "php",
		ScriptPath: filepath.Join(repoRoot, "tools", "php-ast-dump", "bin", "ast-dump.php"),
	}
}

// ParsePath parses a single PHP file or recursively parses all .php files in a directory via NDJSON streaming.
func (p *NikicParser) ParsePath(ctx context.Context, targetPath, rootDir string) (*DumpOutput, error) {
	args := []string{p.ScriptPath, targetPath}
	if rootDir != "" {
		args = append(args, "--root="+rootDir)
	}
	cmd := exec.CommandContext(ctx, p.PHPBin, args...)
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("astbridge: start nikic parser: %w", err)
	}

	out := &DumpOutput{Parser: "nikic/php-parser-v5"}
	reader := bufio.NewReaderSize(stdoutPipe, 1024*1024)
	for {
		line, err := reader.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			var f FileAST
			if uErr := json.Unmarshal(line, &f); uErr != nil {
				_ = cmd.Wait()
				return nil, fmt.Errorf("astbridge: decode AST NDJSON line: %w", uErr)
			}
			out.Files = append(out.Files, f)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			_ = cmd.Wait()
			return nil, fmt.Errorf("astbridge: read stdout: %w", err)
		}
	}
	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("astbridge: nikic parser failed: %w\nstderr: %s", err, stderr.String())
	}
	out.FileCount = len(out.Files)
	return out, nil
}

// ParseSource parses an in-memory PHP code snippet (used heavily by transpiler golden unit tests).
func (p *NikicParser) ParseSource(ctx context.Context, virtualName, phpCode string) (*FileAST, error) {
	dir, err := os.MkdirTemp("", "gopress-ast-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	tmpFile := filepath.Join(dir, filepath.Base(virtualName))
	if err := os.WriteFile(tmpFile, []byte(phpCode), 0o644); err != nil {
		return nil, err
	}
	dump, err := p.ParsePath(ctx, tmpFile, dir)
	if err != nil {
		return nil, err
	}
	if len(dump.Files) == 0 {
		return nil, fmt.Errorf("astbridge: no file output for %s", virtualName)
	}
	return &dump.Files[0], nil
}
