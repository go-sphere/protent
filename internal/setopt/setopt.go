// Package setopt holds the options of the Set<Message> methods. The options are
// made in the root package and read in package runtime.
package setopt

// Options selects the fields to copy from a message.
type Options struct {
	Only, Except, SkipZero []string

	Limited     bool // copy nothing but Only, which may be empty
	SkipAllZero bool
}
