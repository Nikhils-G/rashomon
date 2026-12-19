package bash

import (
	"testing"

	"github.com/Nikhils-G/rashomon/models/internal/modeltest"
)

// FuzzRead: no panic, Step is deterministic, StepAll in chunks equals Step,
// and reader.Run terminates on any bytes.
//
//	GOMAXPROCS=2 go test -run '^$' -fuzz FuzzRead -fuzztime 60s -parallel 2 ./models/bash
func FuzzRead(f *testing.F) {
	for _, s := range []string{
		"", "K=v\n", "export A='x y'\nB=\"${A}\\n\" # c\n", "A=$(id)\nB=`x`\n",
		"\xef\xbb\xbfK=\"a\nb\"\r\nC=${C:-d}${E?m}\n", "K=\xff\x00\xc5\xbf\n", "  K  =  v  \n#\n;x\n=\n",
		"HOME=/h\nA=1\nB=$A${A}~:~root\n", "K=((\\\nZ=1\nK=(;;\\\n\\\n", "K=$(a(\nf(\n{ ;\n", "A=1 /usr/bin/id B=2\nK=$(./x)`/bin/y`\n",
	} {
		f.Add([]byte(s), uint16(3))
	}
	f.Fuzz(func(t *testing.T, src []byte, chunk uint16) {
		modeltest.Check(t, Machine{}, src, []int{int(chunk%97) + 1, int(chunk>>8) + 1})
	})
}
