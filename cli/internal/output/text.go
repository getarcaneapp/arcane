package output

import "fmt"

func PrintText(text string) error {
	if IsTerminal(Stdout()) {
		text = stripControl(text)
	}
	if _, err := fmt.Fprint(Stdout(), text); err != nil {
		return fmt.Errorf("failed to print the output: %w", err)
	}
	return nil
}
