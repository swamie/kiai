//go:build !windows

package main

import (
	"fmt"
	"os"
)

func showError(text string) { fmt.Fprintln(os.Stderr, text) }

func showInfo(text string) { fmt.Println(text) }
