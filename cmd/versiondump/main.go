package main

import (
	"fmt"
	"os"

	"github.com/oleoleg/project-manager/internal/version"
)

func main() {
	what := "server"
	if len(os.Args) > 1 {
		what = os.Args[1]
	}
	switch what {
	case "server":
		fmt.Print(version.Server)
	case "agent":
		fmt.Print(version.Agent)
	case "tray":
		fmt.Print(version.Tray)
	default:
		fmt.Print(version.Server)
	}
}
