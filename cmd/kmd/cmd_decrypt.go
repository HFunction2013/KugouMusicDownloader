package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/HFunction2013/KugouMusicDownloader/internal/decrypt"
)

type decryptItem struct {
	Source string `json:"source"`
	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
}

func isKRCExt(path string) bool {
	return strings.HasSuffix(strings.ToLower(path), ".krc")
}

func isKGMExt(path string) bool {
	lower := strings.ToLower(path)
	for _, s := range []string{".kgm", ".kgma", ".vpr", ".kgm.flac", ".vpr.flac"} {
		if strings.HasSuffix(lower, s) {
			return true
		}
	}
	return false
}

func (a *app) cmdDecrypt(ctx context.Context, args []string) error {
	flags := newFlagSet("decrypt")
	outDir := flags.String("out", "", "output directory (default: same directory as source)")
	flags.StringVar(outDir, "o", "", "alias of --out")
	removeSource := flags.Bool("remove-source", false, "delete the encrypted source file after success")
	jsonOut := flags.Bool("json", false, "output JSON summary")
	pos, err := parseInterspersed(flags, args)
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return fmt.Errorf("usage: kmd decrypt [--out dir] [--remove-source] <file-or-dir...>")
	}

	files := []string{}
	explicitFiles := map[string]bool{}
	failed := 0
	for _, p := range pos {
		info, err := os.Stat(p)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %s: %v\n", p, err)
			failed++
			continue
		}
		if info.IsDir() {
			werr := filepath.WalkDir(p, func(path string, d fs.DirEntry, werr error) error {
				if werr != nil {
					return werr
				}
				if d.IsDir() {
					return nil
				}
				if isKGMExt(path) || isKRCExt(path) || decrypt.IsKGMFile(path) || decrypt.IsKRCFile(path) {
					files = append(files, path)
				}
				return nil
			})
			if werr != nil {
				fmt.Fprintf(os.Stderr, "error: walk %s: %v\n", p, werr)
				failed++
			}
			continue
		}
		explicitFiles[p] = true
		files = append(files, p)
	}

	items := []decryptItem{}
	okCount, failCount, skipCount := 0, failed, 0
	for _, src := range files {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var dst string
		var derr error
		if decrypt.IsKRCFile(src) {
			dst, derr = decryptKRCFileTo(src, *outDir)
		} else {
			dst, derr = decrypt.DecryptKGM(src, *outDir, a.opts.KggDB)
		}
		if derr != nil {
			if errors.Is(derr, decrypt.ErrNotKGM) || errors.Is(derr, decrypt.ErrNotKRC) {
				skipCount++
				if explicitFiles[src] {
					fmt.Fprintf(os.Stderr, "skipped (not a KGM/VPR/KRC file): %s\n", src)
				}
				items = append(items, decryptItem{Source: src, Error: "not a KGM/VPR/KRC file"})
				continue
			}
			failCount++
			fmt.Fprintf(os.Stderr, "FAILED: %s: %v\n", src, derr)
			items = append(items, decryptItem{Source: src, Error: derr.Error()})
			continue
		}
		okCount++
		if *jsonOut {
			fmt.Fprintf(os.Stderr, "OK: %s -> %s\n", src, dst)
		} else {
			fmt.Printf("OK: %s -> %s\n", src, dst)
		}
		items = append(items, decryptItem{Source: src, Output: dst})
		if *removeSource {
			if rerr := os.Remove(src); rerr != nil {
				fmt.Fprintf(os.Stderr, "warning: remove %s: %v\n", src, rerr)
			}
		}
	}
	if *jsonOut {
		printJSON(os.Stdout, map[string]any{
			"decrypted": okCount,
			"failed":    failCount,
			"skipped":   skipCount,
			"items":     items,
		})
	} else {
		fmt.Printf("Done. decrypted=%d failed=%d skipped=%d\n", okCount, failCount, skipCount)
	}
	if failCount > 0 {
		return fmt.Errorf("%d file(s) failed", failCount)
	}
	return nil
}
