package protent

import "github.com/go-sphere/protent/internal/setopt"

// SetOption selects the fields a Set<Message> method copies.
type SetOption func(*setopt.Options)

// Only copies just the given fields.
func Only(fields ...string) SetOption {
	return func(o *setopt.Options) {
		o.Limited = true
		o.Only = append(o.Only, fields...)
	}
}

// Except copies every field but the given ones.
func Except(fields ...string) SetOption {
	return func(o *setopt.Options) { o.Except = append(o.Except, fields...) }
}

// SkipZero leaves the given fields alone when they are zero in the message.
// Without arguments it applies to every field.
func SkipZero(fields ...string) SetOption {
	return func(o *setopt.Options) {
		o.SkipAllZero = o.SkipAllZero || len(fields) == 0
		o.SkipZero = append(o.SkipZero, fields...)
	}
}
