// Command build bundles pistat's front-end into web/dist.
//
// It uses esbuild's Go API rather than a Node toolchain, so the only thing a
// contributor needs installed is Go. The libraries the UI imports are
// committed under web/vendor and mapped onto their import names below; see
// scripts/vendor-web-deps.sh.
//
// Run it from the repository root:
//
//	go run ./web/bundler          # production bundle
//	go run ./web/bundler -dev     # readable output with source maps
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/evanw/esbuild/pkg/api"
)

const (
	sourceDir = "web/src"
	vendorDir = "web/vendor"
	outputDir = "web/dist"

	entryPoint = sourceDir + "/main.tsx"
	indexHTML  = sourceDir + "/index.html"
)

func main() {
	dev := flag.Bool("dev", false, "keep the bundle readable and emit source maps")
	flag.Parse()

	if err := run(*dev); err != nil {
		fmt.Fprintf(os.Stderr, "build: %v\n", err)
		os.Exit(1)
	}
}

func run(dev bool) error {
	if _, err := os.Stat(entryPoint); err != nil {
		return fmt.Errorf("%s not found — run this from the repository root: %w", entryPoint, err)
	}

	aliases, err := vendorAliases()
	if err != nil {
		return err
	}

	if err := os.RemoveAll(outputDir); err != nil {
		return fmt.Errorf("clean %s: %w", outputDir, err)
	}
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", outputDir, err)
	}

	result := api.Build(api.BuildOptions{
		EntryPoints:       []string{entryPoint},
		EntryNames:        "app",
		Outdir:            outputDir,
		Bundle:            true,
		Write:             true,
		Format:            api.FormatESModule,
		Platform:          api.PlatformBrowser,
		Target:            api.ES2020,
		JSX:               api.JSXAutomatic,
		JSXImportSource:   "preact",
		Alias:             aliases,
		MinifyWhitespace:  !dev,
		MinifyIdentifiers: !dev,
		MinifySyntax:      !dev,
		Sourcemap:         sourcemap(dev),
		LogLevel:          api.LogLevelSilent,
	})

	printMessages("warning", api.FormatMessages(result.Warnings, api.FormatMessagesOptions{
		Kind: api.WarningMessage, Color: true, TerminalWidth: 100,
	}))

	if len(result.Errors) > 0 {
		printMessages("error", api.FormatMessages(result.Errors, api.FormatMessagesOptions{
			Kind: api.ErrorMessage, Color: true, TerminalWidth: 100,
		}))
		return fmt.Errorf("%d bundling error(s)", len(result.Errors))
	}

	if err := copyFile(indexHTML, filepath.Join(outputDir, "index.html")); err != nil {
		return err
	}

	return report(result)
}

// vendorAliases maps each import name onto its committed source. esbuild
// resolves an alias target relative to the importing file unless it is
// absolute, so these are made absolute.
func vendorAliases() (map[string]string, error) {
	targets := map[string]string{
		"preact":             "preact/dist/preact.module.js",
		"preact/hooks":       "preact/hooks/dist/hooks.module.js",
		"preact/jsx-runtime": "preact/jsx-runtime/dist/jsxRuntime.module.js",
		"uplot":              "uplot/dist/uPlot.esm.js",
	}

	aliases := make(map[string]string, len(targets))
	for name, relative := range targets {
		absolute, err := filepath.Abs(filepath.Join(vendorDir, relative))
		if err != nil {
			return nil, fmt.Errorf("resolve %s: %w", relative, err)
		}
		if _, err := os.Stat(absolute); err != nil {
			return nil, fmt.Errorf("vendored %s missing — run scripts/vendor-web-deps.sh: %w", name, err)
		}
		aliases[name] = absolute
	}

	return aliases, nil
}

func sourcemap(dev bool) api.SourceMap {
	if dev {
		return api.SourceMapLinked
	}
	return api.SourceMapNone
}

func printMessages(kind string, messages []string) {
	for _, message := range messages {
		fmt.Fprintf(os.Stderr, "%s: %s", kind, message)
	}
}

func report(result api.BuildResult) error {
	root, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("locate working directory: %w", err)
	}

	for _, file := range result.OutputFiles {
		info, err := os.Stat(file.Path)
		if err != nil {
			return err
		}

		name, err := filepath.Rel(root, file.Path)
		if err != nil {
			name = file.Path
		}

		fmt.Printf("%-20s %6.1f KiB\n", name, float64(info.Size())/1024)
	}

	return nil
}

func copyFile(source, destination string) error {
	in, err := os.Open(source)
	if err != nil {
		return fmt.Errorf("open %s: %w", source, err)
	}
	defer in.Close()

	out, err := os.Create(destination)
	if err != nil {
		return fmt.Errorf("create %s: %w", destination, err)
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return fmt.Errorf("copy %s: %w", source, err)
	}

	return out.Close()
}
