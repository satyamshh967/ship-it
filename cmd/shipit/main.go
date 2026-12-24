// Command shipit deploys apps to this machine.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/satyamshh967/ship-it/internal/deploy"
)

const (
	domainFile = "/etc/shipit/domain" // written by host/setup.sh
	usage      = `Usage: sudo shipit deploy https://github.com/OWNER/REPO --name APP

Builds the repo's Dockerfile and puts the app online at https://APP.YOUR-DOMAIN.
Deploying the same name again replaces the running version.
`
)

var errUsage = errors.New("wrong arguments")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		if errors.Is(err, errUsage) {
			fmt.Fprint(os.Stderr, usage)
			os.Exit(2)
		}
		fmt.Fprintln(os.Stderr, "\nError:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer) error {
	repo, name, err := parseArgs(args)
	if err != nil {
		return err
	}
	if os.Geteuid() != 0 {
		return errors.New("run this as root, with sudo")
	}
	domain, err := os.ReadFile(domainFile)
	if err != nil {
		return fmt.Errorf("this machine is not set up yet; run host/setup.sh: %w", err)
	}
	d, err := deploy.New(strings.TrimSpace(string(domain)), out)
	if err != nil {
		return err
	}
	url, err := d.Deploy(ctx, repo, name)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "\nLive at %s\nThe first deploy of a new name can take a minute to get its certificate.\n", url)
	return err
}

// parseArgs accepts --name before or after the repo.
func parseArgs(args []string) (repo, name string, err error) {
	if len(args) == 0 || args[0] != "deploy" {
		return "", "", errUsage
	}
	flags := flag.NewFlagSet("deploy", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&name, "name", "", "")
	if flags.Parse(args[1:]) != nil || flags.NArg() == 0 {
		return "", "", errUsage
	}
	repo = flags.Arg(0)
	if flags.Parse(flags.Args()[1:]) != nil || flags.NArg() != 0 || name == "" {
		return "", "", errUsage
	}
	return repo, name, nil
}
