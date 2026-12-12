package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"netbridgepro/internal/config"
	"netbridgepro/internal/tui"
)

const version = "0.1.0-alpha.1"

func printHelp(w io.Writer) {
	fmt.Fprintln(w, "NetBridge Pro v"+version)
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Usage: netbridge <command> [options]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Commands:")
	fmt.Fprintln(w, "  menu       Open management console")
	fmt.Fprintln(w, "  version    Show version")
	fmt.Fprintln(w, "  help       Show help")
	fmt.Fprintln(w, "  validate   Validate legacy JSON configuration")
	fmt.Fprintln(w, "  validate-mvp  Validate MVP configuration")
	fmt.Fprintln(w, "  server     Start MVP tunnel server")
	fmt.Fprintln(w, "  client     Start MVP tunnel client")
	fmt.Fprintln(w, "  init       Generate deployment certificates and configuration")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Example:")
	fmt.Fprintln(w, "  netbridge validate --config config.json")
}

func run(args []string, out, errOut io.Writer) int {
	if len(args) == 0 {
		printHelp(out)
		return 0
	}

	switch args[0] {
	case "help", "--help", "-h":
		printHelp(out)
		return 0

	case "version", "--version", "-v":
		fmt.Fprintln(out, "NetBridge Pro v"+version)
		return 0

	case "validate":
		fs := flag.NewFlagSet("validate", flag.ContinueOnError)
		fs.SetOutput(errOut)

		path := fs.String("config", "", "Path to JSON configuration")

		if err := fs.Parse(args[1:]); err != nil {
			if err == flag.ErrHelp {
				return 0
			}
			return 2
		}

		if *path == "" || fs.NArg() != 0 {
			fmt.Fprintln(errOut, "Usage: netbridge validate --config <file>")
			return 2
		}

		c, err := config.Load(*path)
		if err != nil {
			fmt.Fprintln(errOut, "Configuration error:", err)
			return 1
		}

		fmt.Fprintln(out, "Configuration valid")
		fmt.Fprintln(out, "Role:", c.Role)
		fmt.Fprintln(out, "Pool size:", c.PoolSize)
		fmt.Fprintln(out, "Mappings:", len(c.Mappings))

		return 0

	case "menu":
		if len(args) != 1 {
			fmt.Fprintln(errOut, "Usage: netbridge menu")
			return 2
		}
		info, _ := os.Stdout.Stat()
		color := info != nil && info.Mode()&os.ModeCharDevice != 0 && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb"
		return tui.Run(os.Stdin, out, version, color)

	case "init":
		return runInit(args[1:], out, errOut)

	case "server", "client", "validate-mvp":
		return runRuntimeCommand(args[0], args[1:], out, errOut)

	default:
		fmt.Fprintln(errOut, "Unknown command:", args[0])
		return 2
	}
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
