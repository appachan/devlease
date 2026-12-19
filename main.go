package main

import (
	"os"

	"github.com/appachan/devlease/cmd"
)

// version は、ビルド時に -ldflags "-X main.version=..." で埋め込む。
var version = "dev"

func main() {
	os.Exit(cmd.Execute(version))
}
