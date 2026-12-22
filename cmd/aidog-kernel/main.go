// aidog-kernel: headless kernel entry. Skeleton only: parses --version.
package main

import (
	"flag"
	"fmt"
)

// version is injected at build time: go build -ldflags "-X main.version=$(cat .version)".
var version = "dev"

func main() {
	v := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if *v {
		fmt.Println(version)
	}
}
