package api

import (
	"errors"
	"reflect"
	"strconv"
	"strings"

	"github.com/go-playground/validator/v10"
)

// requestValidator is the echo.Validator over the validate tags of requests.
type requestValidator struct{ v *validator.Validate }

// described is a request with its own words for a validation failure.
type described interface{ validationMessage() string }

func newValidator() *requestValidator {
	v := validator.New(validator.WithRequiredStructEnabled())
	// Failures name the JSON field.
	v.RegisterTagNameFunc(func(f reflect.StructField) string {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" || name == "-" {
			return strings.ToLower(f.Name)
		}
		return name
	})
	// min and max count characters; these count bytes.
	bytes := func(ok func(length, limit int) bool) validator.Func {
		return func(f validator.FieldLevel) bool {
			limit, err := strconv.Atoi(f.Param())
			return err == nil && ok(f.Field().Len(), limit)
		}
	}
	for tag, fn := range map[string]validator.Func{
		"minbytes": bytes(func(n, limit int) bool { return n >= limit }),
		"maxbytes": bytes(func(n, limit int) bool { return n <= limit }),
	} {
		if err := v.RegisterValidation(tag, fn); err != nil {
			panic(err)
		}
	}
	return &requestValidator{v}
}

// Validate checks a struct, or each struct of a list.
func (r *requestValidator) Validate(i any) error {
	var err error
	if list := reflect.Indirect(reflect.ValueOf(i)); list.Kind() == reflect.Slice {
		err = r.v.Var(list.Interface(), "dive")
	} else {
		err = r.v.Struct(i)
	}
	var failed validator.ValidationErrors
	if !errors.As(err, &failed) {
		return err
	}
	message := describe(failed)
	if d, ok := i.(described); ok {
		message = d.validationMessage()
	}
	return httpError{400, "validation_failed", message}
}

func describe(failed validator.ValidationErrors) string {
	out := make([]string, len(failed))
	for i, f := range failed {
		// The namespace starts with the name of the Go type.
		field := f.Field()
		if _, rest, ok := strings.Cut(f.Namespace(), "."); ok {
			field = rest
		}
		switch {
		case strings.HasPrefix(f.Tag(), "required"):
			out[i] = field + " is required"
		case f.Tag() == "oneof":
			out[i] = field + " must be one of: " + f.Param()
		case strings.HasPrefix(f.Tag(), "min"):
			out[i] = field + " must be at least " + f.Param()
		case strings.HasPrefix(f.Tag(), "max"):
			out[i] = field + " must be at most " + f.Param()
		default:
			out[i] = field + " is invalid"
		}
	}
	return strings.Join(out, "; ")
}
