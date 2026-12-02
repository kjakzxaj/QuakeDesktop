//go:build !windows

package main

import (
	"fmt"
	"os"
)

func openUI(url string) error {
	fmt.Fprintf(os.Stderr, "当前平台不启动窗口。本地界面: %s\n", url)
	select {}
}

func fatalError(title, msg string) {
	fmt.Fprintf(os.Stderr, "%s: %s\n", title, msg)
}
