package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"docksmith/internal/build"
	"docksmith/internal/image"
	"docksmith/internal/runtime"
)

type envListFlag []string

func (e *envListFlag) String() string {
	return strings.Join(*e, ",")
}

func (e *envListFlag) Set(value string) error {
	parts := strings.SplitN(value, "=", 2)
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" {
		return fmt.Errorf("invalid env value %q, expected KEY=VALUE", value)
	}
	*e = append(*e, value)
	return nil
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		printRootUsage()
		return nil
	}

	switch args[0] {
	case "build":
		return runBuild(args[1:])
	case "import":
		return runImport(args[1:])
	case "images":
		return runImages(args[1:])
	case "run":
		return runRun(args[1:])
	case "rmi":
		return runRMI(args[1:])
	case "-h", "--help", "help":
		printRootUsage()
		return nil
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func runBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	fs.SetOutput(os.Stdout)

	tag := fs.String("t", "", "image reference in the form name:tag")
	noCache := fs.Bool("no-cache", false, "disable build cache")

	if err := fs.Parse(args); err != nil {
		return err
	}

	remaining := fs.Args()
	if *tag == "" {
		return errors.New("build requires -t name:tag")
	}
	if len(remaining) != 1 {
		return errors.New("build requires exactly one context path")
	}

	return build.Run(build.Options{
		Tag:         *tag,
		NoCache:     *noCache,
		ContextPath: remaining[0],
	})
}

func runImages(args []string) error {
	fs := flag.NewFlagSet("images", flag.ContinueOnError)
	fs.SetOutput(os.Stdout)

	if err := fs.Parse(args); err != nil {
		return err
	}
	if len(fs.Args()) != 0 {
		return errors.New("images does not accept positional arguments")
	}

	images, err := image.List()
	if err != nil {
		return err
	}
	if len(images) == 0 {
		fmt.Println("no images found")
		return nil
	}

	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "Name\tTag\tID\tCreated")
	for _, img := range images {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", img.Name, img.Tag, img.ID12(), img.Created)
	}
	_ = tw.Flush()
	return nil
}

func runImport(args []string) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	fs.SetOutput(os.Stdout)

	if err := fs.Parse(args); err != nil {
		return err
	}
	bundles := fs.Args()
	if len(bundles) == 0 {
		return errors.New("import requires at least one bundle path")
	}

	results, err := image.ImportBundles(bundles)
	if err != nil {
		return err
	}
	for _, result := range results {
		fmt.Fprintf(os.Stdout, "imported %s (%d layers)\n", result.Ref, len(result.LayerDigests))
	}
	return nil
}

func runRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(os.Stdout)

	var envs envListFlag
	fs.Var(&envs, "e", "environment variable override in KEY=VALUE form")

	if err := fs.Parse(args); err != nil {
		return err
	}

	remaining := fs.Args()
	if len(remaining) == 0 {
		return errors.New("run requires image reference name:tag")
	}

	return runtime.Run(runtime.Options{
		ImageRef: remaining[0],
		Env:      []string(envs),
		Cmd:      remaining[1:],
	})
}

func runRMI(args []string) error {
	fs := flag.NewFlagSet("rmi", flag.ContinueOnError)
	fs.SetOutput(os.Stdout)

	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if len(remaining) != 1 {
		return errors.New("rmi requires exactly one image reference name:tag")
	}

	result, err := image.RemoveWithReport(remaining[0])
	if err != nil {
		return err
	}
	for _, digest := range result.MissingLayerFiles {
		fmt.Fprintf(os.Stdout, "warning: layer file missing during delete: %s\n", digest)
	}
	return nil
}

func printRootUsage() {
	fmt.Println("docksmith: local image builder and runner")
	fmt.Println()
	fmt.Println("Usage:")
	fmt.Println("  docksmith <command> [options]")
	fmt.Println()
	fmt.Println("Commands:")
	fmt.Println("  build    Build an image from a context")
	fmt.Println("  import   Import offline base image bundles")
	fmt.Println("  images   List local images")
	fmt.Println("  run      Run a local image")
	fmt.Println("  rmi      Remove a local image")
	fmt.Println()
	fmt.Println("Run 'docksmith <command> -h' for command options")
}
