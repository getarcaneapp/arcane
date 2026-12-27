package output

import "fmt"

func Line(text string) error {
	defer SuspendProgress()()
	_, err := fmt.Fprintln(Stdout(), stripControl(text))
	return err
}
