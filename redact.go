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
func RedactDeep(m proto.Message) proto.Message {
	if m == nil || !hasSensitive(m.ProtoReflect()) {
		return m
	}
	m = proto.Clone(m)
	redact(m.ProtoReflect())
	return m
}

func isSensitive(fd protoreflect.FieldDescriptor) bool {
	return proto.GetExtension(fd.Options(), protentpb.E_Column).(*protentpb.Column).GetSensitive()
}

func hasSensitive(m protoreflect.Message) bool {
	found := false
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		found = isSensitive(fd)
		if !found {
			rangeMessages(fd, v, func(m protoreflect.Message) bool {
				found = hasSensitive(m)
				return !found
			})
		}
		return !found
	})
	return found
}

func redact(m protoreflect.Message) {
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		if isSensitive(fd) {
			m.Clear(fd)
			return true
		}
		rangeMessages(fd, v, func(m protoreflect.Message) bool {
			redact(m)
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
