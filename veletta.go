package main

import (
	"errors"
	"fmt"
	"github.com/ludusrusso/veletta/pkg/project"
	"os"
	"os/exec"
)

func main() {
	if err := project.Execute(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() > 0 {
			os.Exit(exit.ExitCode())
		}
		os.Exit(1)
	}
}
