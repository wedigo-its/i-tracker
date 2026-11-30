//go:build !windows

// box_other.go
// The setup box exists on Windows only; this keeps go build ./... green elsewhere

package setupui

// Box is empty off Windows; Open never returns one.
type Box struct{}

// Open fails off Windows.
func Open(Deps) (*Box, error) { return nil, ErrUnsupported }

func (*Box) Begin(Text, float64) {}
func (*Box) Finish(Text)         {}
func (*Box) Fail(Text)           {}
func (*Box) Wait()               {}
