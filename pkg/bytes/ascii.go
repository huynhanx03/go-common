package bytes

// IsDigit reports whether c is an ASCII decimal digit ('0' through '9').
func IsDigit(c byte) bool {
	return c-'0' <= '9'-'0'
}

// IsLetter reports whether c is an ASCII letter ('A' through 'Z' or 'a' through 'z').
func IsLetter(c byte) bool {
	c |= 0x20
	return c-'a' <= 'z'-'a'
}

// IsAlnum reports whether c is an ASCII letter or decimal digit.
func IsAlnum(c byte) bool {
	return IsDigit(c) || IsLetter(c)
}

// IsASCIINameByte reports whether c is an ASCII letter, digit, or one
// of '.', '_', and '-'.
func IsASCIINameByte(c byte) bool {
	return IsAlnum(c) || c == '.' || c == '_' || c == '-'
}

// IsASCIILowerNameByte reports whether c is a lowercase ASCII name byte.
func IsASCIILowerNameByte(c byte) bool {
	return IsASCIINameByte(c) && !(c >= 'A' && c <= 'Z')
}

// IsASCIIIdentifierByte reports whether c is an ASCII name byte or ':'.
func IsASCIIIdentifierByte(c byte) bool {
	return IsASCIINameByte(c) || c == ':'
}
