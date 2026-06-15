package audit

import "regexp"

var actionRe = regexp.MustCompile(`^[a-z_]+\.[a-z_]+$`)

// Entry 是一次审计写入的数据体。Before/After 为 nil 时落空字符串非 SQL NULL。
type Entry struct {
	Actor      Actor
	Action     string
	ObjectType string
	ObjectID   string
	Before     any
	After      any
	Context    map[string]any
}

func (e Entry) Validate() error {
	if e.Actor == nil {
		return ErrEntryActorNil
	}
	if e.Action == "" {
		return ErrEntryActionEmpty
	}
	if !actionRe.MatchString(e.Action) {
		return ErrActionFormatInvalid
	}
	return nil
}
