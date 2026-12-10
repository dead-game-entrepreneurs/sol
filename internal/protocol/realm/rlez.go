package realm

// RLEZ is the zero-run compression of Return to Arms character blobs: a 0x00
// byte is followed by the count of further zeros it stands for.

// Decompress expands an RLEZ stream.
func Decompress(in []byte) []byte {
	var out []byte
	for i := 0; i < len(in); i++ {
		out = append(out, in[i])
		if in[i] == 0 {
			if i+1 >= len(in) {
				break
			}
			i++
			out = append(out, make([]byte, in[i])...)
		}
	}
	return out
}

// Compress encodes in as RLEZ, at most 255 extra zeros per run.
func Compress(in []byte) []byte {
	var out []byte
	for i := 0; i < len(in); {
		if in[i] != 0 {
			out = append(out, in[i])
			i++
			continue
		}
		i++
		run := 0
		for i < len(in) && in[i] == 0 && run < 255 {
			i++
			run++
		}
		out = append(out, 0, byte(run))
	}
	return out
}

// CompressedPrefix returns the length of the shortest prefix of in, from
// offset skip, that expands to at least size bytes; ok is false if none does.
func CompressedPrefix(in []byte, skip, size int) (n int, ok bool) {
	expanded := 0
	for i := skip; i < len(in); {
		b := in[i]
		i++
		expanded++
		if b == 0 {
			if i >= len(in) {
				return 0, false
			}
			expanded += int(in[i])
			i++
		}
		if expanded >= size {
			return i, true
		}
	}
	return 0, false
}
