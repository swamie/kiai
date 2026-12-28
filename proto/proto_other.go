//go:build !windows && !linux

package proto

import "errors"

var errUnsupported = errors.New("Kiai cannot open links from osucollector.com on this computer yet. Paste the link into Kiai instead.")

func Supported() bool   { return false }
func Registered() bool  { return false }
func Register() error   { return errUnsupported }
func Unregister() error { return errUnsupported }

func OpenBrowser(url string) error { return start("open", url) }
