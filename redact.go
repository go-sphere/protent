package protent

import (
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	protentpb "github.com/go-sphere/protent/sphere/protent"
)

// RedactDeep clears the fields marked sensitive in m and in every message
// inside it. It returns m itself if there is nothing to clear and a cleared
// copy otherwise; m is never changed, so it may be shared. The result has the
// dynamic type of m. A nil message is returned as it is, and the content of a
// google.protobuf.Any is not inspected.
func RedactDeep[M proto.Message](m M) M {
	s := make(sensitive)
	if any(m) == nil || !s.in(m.ProtoReflect()) {
		return m
	}
	m = proto.Clone(m).(M)
	s.clear(m.ProtoReflect())
	return m
}

// sensitive remembers the option of the fields seen by one call: reading an
// option is slow, and a list has the same fields many times.
type sensitive map[protoreflect.FieldDescriptor]bool

func (s sensitive) field(fd protoreflect.FieldDescriptor) bool {
	v, ok := s[fd]
	if !ok {
		v = isSensitive(fd)
		s[fd] = v
	}
	return v
}

func isSensitive(fd protoreflect.FieldDescriptor) bool {
	return proto.GetExtension(fd.Options(), protentpb.E_Column).(*protentpb.Column).GetSensitive()
}

func (s sensitive) in(m protoreflect.Message) bool {
	found := false
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		found = s.field(fd)
		if !found {
			rangeMessages(fd, v, func(m protoreflect.Message) bool {
				found = s.in(m)
				return !found
			})
		}
		return !found
	})
	return found
}

func (s sensitive) clear(m protoreflect.Message) {
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		if s.field(fd) {
			m.Clear(fd)
			return true
		}
		rangeMessages(fd, v, func(m protoreflect.Message) bool {
			s.clear(m)
			return true
		})
		return true
	})
}

// rangeMessages calls fn for each message in the field until it returns false.
func rangeMessages(fd protoreflect.FieldDescriptor, v protoreflect.Value, fn func(protoreflect.Message) bool) {
	switch {
	case fd.IsMap():
		if fd.MapValue().Message() != nil {
			v.Map().Range(func(_ protoreflect.MapKey, v protoreflect.Value) bool { return fn(v.Message()) })
		}
	case fd.Message() == nil:
	case fd.IsList():
		for i := range v.List().Len() {
			if !fn(v.List().Get(i).Message()) {
				return
			}
		}
	default:
		fn(v.Message())
	}
}
