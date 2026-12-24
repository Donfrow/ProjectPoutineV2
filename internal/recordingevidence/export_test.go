package recordingevidence

import "os"

func (o *Owner) FailReplaceForTest() {
	o.replace = func(string, string) error { return os.ErrPermission }
}
