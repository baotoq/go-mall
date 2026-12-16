package server

import (
	"buf.build/go/protovalidate"
	"github.com/go-kratos/kratos/v3/middleware"
	"github.com/go-kratos/kratos/v3/middleware/validate"
	"google.golang.org/protobuf/proto"
)

// ProtoValidation validates requests against their Protobuf annotations.
func ProtoValidation() middleware.Middleware {
	return validate.Validator(func(request any) error {
		if message, ok := request.(proto.Message); ok {
			return protovalidate.Validate(message)
		}
		return nil
	})
}
