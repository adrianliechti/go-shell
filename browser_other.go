//go:build !windows

package shell

func (b BrowserOptions) launch(args []string, run func(instance string, args, urls []string) error) error {
	return run("", args, nil)
}
