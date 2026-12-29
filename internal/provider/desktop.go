package provider

// Counts uses the same cached input accounting as the provider meter.
func (r Result) Counts(source string) (input, output int) {
	c := call(source, "", r.Usage)
	if c.Input != nil {
		input = int(*c.Input)
	}
	if c.Output != nil {
		output = int(*c.Output)
	}
	return
}
