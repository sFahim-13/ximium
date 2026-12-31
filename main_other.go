//go:build !windows

package main

import "fmt"

func main() {
	fmt.Println("Ximium is a Windows program. To work on it here, run: go run ./cmd/devserver")
}
