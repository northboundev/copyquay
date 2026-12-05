package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/northboundev/copyquay/internal/agent"
)

const version = "0.1.0"

func main() {
	detachScheduledConsole(os.Args[1:])
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: copyquay <serve|agent|version>")
	}
	switch args[0] {
	case "serve":
		return runServe(ctx, args[1:])
	case "agent":
		return runAgent(ctx, args[1:])
	case "version":
		if len(args) != 1 {
			return errors.New("usage: copyquay version")
		}
		if hardenedBuild {
			fmt.Println("copyquay " + version + " (hardened)")
		} else {
			fmt.Println("copyquay " + version)
		}
		return nil
	case "help", "-h", "--help":
		fmt.Println("usage: copyquay <serve|agent|version>")
		return nil
	default:
		return errors.New("usage: copyquay <serve|agent|version>")
	}
}

func runAgent(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("agent", flag.ContinueOnError)
	url := flags.String("hub", "", "Copyquay hub URL")
	sendOnly := flags.Bool("send-only", false, "Send changes without applying remote clips")
	receiveOnly := flags.Bool("receive-only", false, "Apply remote clips without sending changes")
	noDefaultIgnores := flags.Bool("no-default-ignores", false, "Disable the default password-manager application exclusions")
	var ignoreApps []string
	flags.Func("ignore-app", "Exclude focused applications by name or ID (repeatable, comma-separated)", func(apps string) error {
		ignoreApps = append(ignoreApps, apps)
		return nil
	})
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || (*sendOnly && *receiveOnly) {
		return errors.New("usage: copyquay agent --hub URL [--send-only | --receive-only] [--ignore-app NAME] [--no-default-ignores]")
	}
	client, err := agent.NewClient(*url, permitsHTTP(*url))
	if err != nil {
		return err
	}
	clipboard, err := agent.SystemClipboard()
	if err != nil {
		return err
	}
	return agent.Run(ctx, client, clipboard, agent.Options{
		Send: !*receiveOnly, Receive: !*sendOnly, IgnoreApps: ignoreApps, NoDefaultIgnores: *noDefaultIgnores,
	})
}
