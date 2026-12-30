package clockwork

func Label(s string) string {
	if s == "" {
		return "untitled"
	}
	return s
}
