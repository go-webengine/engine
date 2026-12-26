package js

import (
	"testing"
)

// TestAtobBinaryString covers the chain a real client runs to show a binary
// attachment, byte for byte:
//
//	atob(base64) -> Uint8Array.from(s, c => c.charCodeAt(0)) -> new Blob(...)
//
// atob must return a binary string: each byte becomes one code unit in 0..255.
// Building that Go string from raw bytes breaks it, because this runtime
// decodes Go strings as UTF-8 — every byte >= 0x80 is an invalid standalone
// sequence and comes back as U+FFFD (65533) instead of its own value.
//
// Measured before this fix: atob of a PNG's own base64 had charCodeAt(0) ==
// 65533 for a 0x89 byte, and the Uint8Array built from it held 0xFD. Those
// corrupted bytes then reached the image decoder, so the attachment never
// appeared — the image request succeeded and produced nothing visible.
func TestAtobBinaryString(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		// 0x89 0x50 0x4E 0x47 — the PNG signature's first four bytes.
		var b64 = 'iVBORw==';
		var s = atob(b64);
		console.log('len=' + s.length);
		var codes = [];
		for (var i = 0; i < s.length; i++) codes.push(s.charCodeAt(i));
		console.log('codes=' + codes.join(','));
		var u8 = Uint8Array.from(s, function (c) { return c.charCodeAt(0); });
		console.log('bytes=' + Array.from(u8).join(','));
		// NB: btoa over a binary string is a separate concern and is not
		// asserted here — only atob's byte fidelity is this test's subject.
	`))
	mustHave(t, logs,
		"len=4",
		"codes=137,80,78,71", // 0x89 0x50 0x4E 0x47
		"bytes=137,80,78,71",
	)
}
