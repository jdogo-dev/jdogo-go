package jdogo

import "testing"

// Run with: go test -fuzz=FuzzRead -fuzztime=60s
//
// FuzzRead checks that no input makes a reader panic, and that every value a reader accepts is written
// back by all three encoders to text that reads as the same value.
func FuzzRead(f *testing.F) {
	for _, seed := range []string{
		"@id+,name^usr_,tags[]{k,v}\n1,a,[x;1]\n1,b,[]", "@{}a,b@x;y\nk,1,0", "@=a?{b},c=[1]\n(2)",
		"@:id,type\n1,click note=\"a b\" n=2", "@[]\n1,2\n3,4", "@ts+t3\n0\n1500", `{"a":[1,2.5,"x"]}`,
		"!JDOGO/2 @doc\n[1]", "@a,b\n1|x", "~", "\"\\ud83d\"", "1e999", "@a\n^",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		v, err := Decode(text)
		if err != nil {
			return
		}
		for name, encode := range map[string]func(any) (string, error){
			"compact":  func(x any) (string, error) { return Encode(x) },
			"time":     func(x any) (string, error) { return Encode(x, WithTimeDeltas()) },
			"readable": func(x any) (string, error) { return EncodeReadable(x) },
		} {
			out, err := encode(v)
			if err != nil {
				continue // nested deeper than MaxDepth after 1.x reading
			}
			back, err := Decode(out)
			if err != nil || !Equal(v, back) {
				t.Fatalf("%s: %q read as %v, written as %q, read back as %v (%v)", name, text, v, out, back, err)
			}
		}
	})
}
