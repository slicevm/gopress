#!/usr/bin/env php
<?php
declare(strict_types=1);

/**
 * GoPress PHP AST Dumper (nikic/PHP-Parser v5)
 *
 * Usage:
 *   php bin/ast-dump.php <file-or-dir> [--root=<base-dir>]
 *
 * Outputs canonical JSON to stdout:
 * {
 *   "parser": "nikic/php-parser-v5",
 *   "files": [
 *     {
 *       "path": "relative/path.php",
 *       "sha256": "...",
 *       "stmts": [ ... JSON-serialized nikic AST with resolved names & line spans ... ],
 *       "errors": []
 *     }
 *   ]
 * }
 */

require __DIR__ . '/../vendor/autoload.php';

ini_set('memory_limit', '1024M');

use PhpParser\Error;
use PhpParser\NodeTraverser;
use PhpParser\NodeVisitor\NameResolver;
use PhpParser\ParserFactory;

if ($argc < 2) {
    fwrite(STDERR, "Usage: php ast-dump.php <file-or-dir> [--root=<dir>]\n");
    exit(2);
}

$target = $argv[1];
$rootDir = null;
for ($i = 2; $i < $argc; $i++) {
    if (str_starts_with($argv[$i], '--root=')) {
        $rootDir = substr($argv[$i], 7);
    }
}

$realTarget = realpath($target);
if ($realTarget === false) {
    fwrite(STDERR, "Target not found: {$target}\n");
    exit(1);
}

if ($rootDir === null) {
    $rootDir = is_dir($realTarget) ? $realTarget : dirname($realTarget);
} else {
    $realRoot = realpath($rootDir);
    if ($realRoot !== false) {
        $rootDir = $realRoot;
    }
}
$rootDir = rtrim(str_replace('\\', '/', $rootDir), '/');

$files = [];
if (is_file($realTarget)) {
    $files[] = $realTarget;
} else {
    $it = new RecursiveIteratorIterator(
        new RecursiveDirectoryIterator($realTarget, FilesystemIterator::SKIP_DOTS)
    );
    foreach ($it as $file) {
        /** @var SplFileInfo $file */
        if ($file->isFile() && strtolower($file->getExtension()) === 'php') {
            $files[] = $file->getPathname();
        }
    }
    sort($files);
}

$parser = (new ParserFactory())->createForNewestSupportedVersion();
$traverser = new NodeTraverser();
$traverser->addVisitor(new NameResolver(null, [
    'preserveOriginalNames' => true,
    'replaceNodes' => true,
]));

// Stream NDJSON (one FileAST JSON object per line) for O(1) memory scaling to huge codebases.
foreach ($files as $absPath) {
    $normPath = str_replace('\\', '/', $absPath);
    $relPath = str_starts_with($normPath, $rootDir . '/')
        ? substr($normPath, strlen($rootDir) + 1)
        : basename($normPath);

    $code = file_get_contents($absPath);
    if ($code === false) {
        echo json_encode([
            'path' => $relPath,
            'sha256' => '',
            'stmts' => [],
            'errors' => ["Failed to read file: {$absPath}"],
        ], JSON_INVALID_UTF8_SUBSTITUTE) . "\n";
        continue;
    }

    $hash = hash('sha256', $code);
    try {
        $stmts = $parser->parse($code);
        if ($stmts !== null) {
            $stmts = $traverser->traverse($stmts);
        } else {
            $stmts = [];
        }
        $rec = [
            'path' => $relPath,
            'sha256' => $hash,
            'stmts' => $stmts,
            'errors' => [],
        ];
    } catch (Error $e) {
        $rec = [
            'path' => $relPath,
            'sha256' => $hash,
            'stmts' => [],
            'errors' => [$e->getMessage()],
        ];
    }

    $line = json_encode($rec, JSON_INVALID_UTF8_SUBSTITUTE);
    if ($line === false) {
        fwrite(STDERR, "JSON encode error for {$relPath}: " . json_last_error_msg() . "\n");
        exit(1);
    }
    echo $line . "\n";
    unset($stmts, $rec, $code, $line);
}
