//go:build !windows && !linux && !darwin

package pcmemory

// Reader is a stub. Process memory is implemented on Windows, Linux, and macOS.
type Reader struct{}

func NewReader() *Reader { return &Reader{} }

func (r *Reader) Close() {}

func (r *Reader) List(string, bool) ([]Process, error) {
	return nil, ErrUnsupported
}

func (r *Reader) Read(_ uint32, ops []Op) (Outcome, error) {
	if len(ops) > MaxOps {
		return Outcome{}, ErrTooManyOps
	}
	return Outcome{}, ErrUnsupported
}

func (r *Reader) Write(_ uint32, ops []WriteOp) (Outcome, error) {
	if len(ops) > MaxOps {
		return Outcome{}, ErrTooManyOps
	}
	return Outcome{}, ErrUnsupported
}

func (r *Reader) Modules(uint32) (ModuleSet, error) {
	return ModuleSet{}, ErrUnsupported
}

func (r *Reader) ImagePath(uint32) (string, error) {
	return "", ErrUnsupported
}
