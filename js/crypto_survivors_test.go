// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import "testing"

// --- subtle.sign/verify: !ok guard on keyMaterial's own result
// (crypto.go:105, crypto.go:121) ---
//
// crypto.subtle.sign/verify always end up rejecting a bad key one way or
// another — even with the guard deleted, keyMaterial's zero-value hashName
// ("") still fails hashNew/hmacBytes a few lines later, producing a
// rejection either way. What distinguishes a correct run from the mutant is
// the EXACT rejection message: "...: unsupported key" (the guard's own
// message) versus "...: unsupported hash " (the fallback path the mutant
// falls through to instead).
func TestCryptoSignRejectsUnsupportedKeyWithExactMessage(t *testing.T) {
	_, logs, res := runJS(t, page(`
		var enc = new TextEncoder();
		crypto.subtle.sign('HMAC', {}, enc.encode('x')).catch(function(e) {
			console.log('msg=' + e.message);
		});
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "msg=sign: unsupported key")
	if has(logs, "unsupported hash") {
		t.Fatalf("expected the key guard's own message, not the hash fallback: %v", logs)
	}
}

func TestCryptoVerifyRejectsUnsupportedKeyWithExactMessage(t *testing.T) {
	_, logs, res := runJS(t, page(`
		var enc = new TextEncoder();
		crypto.subtle.verify('HMAC', {}, enc.encode('sig'), enc.encode('x')).catch(function(e) {
			console.log('msg=' + e.message);
		});
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "msg=verify: unsupported key")
	if has(logs, "unsupported hash") {
		t.Fatalf("expected the key guard's own message, not the hash fallback: %v", logs)
	}
}

// --- keyMaterial: err != nil guard on hex.DecodeString (crypto.go:193) ---
//
// importKey always produces a well-formed __rawHex, so this guard is only
// reachable via a hand-crafted key object (a plain JS object literal with
// its own __rawHex/__hash, shaped the same way importKey's own output is).
// With the guard working, an invalid-hex __rawHex makes sign() reject. If
// the guard were skipped, hex.DecodeString's own partial (empty, valid)
// result would be used as the HMAC key and sign() would wrongly RESOLVE
// instead of rejecting — resolve vs. reject is the observable difference.
func TestCryptoSignRejectsKeyWithInvalidHexRawHex(t *testing.T) {
	_, logs, res := runJS(t, page(`
		var enc = new TextEncoder();
		var key = { __rawHex: 'zz', __hash: 'SHA-256' };
		crypto.subtle.sign('HMAC', key, enc.encode('x')).then(function() {
			console.log('resolved');
		}, function(e) {
			console.log('rejected:' + e.message);
		});
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "rejected:sign: unsupported key")
	if has(logs, "resolved") {
		t.Fatalf("a key with invalid-hex __rawHex must not let sign() resolve: %v", logs)
	}
}

// --- newUint8Array: err != nil guard on vm.New(Uint8Array, ...)
// (crypto.go:320) ---
//
// TextEncoder.encode (encoding.go:36) is the one real JS-reachable caller.
// Deleting the global Uint8Array constructor makes vm.New fail, which must
// make encode() return undefined rather than panicking on a nil/zero object.
func TestNewUint8ArrayReturnsUndefinedWhenCtorMissing(t *testing.T) {
	_, logs, res := runJS(t, page(`
		delete globalThis.Uint8Array;
		var enc = new TextEncoder();
		var r = enc.encode('hi');
		console.log('result=' + (r === undefined ? 'undefined' : typeof r));
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "result=undefined")
}

// --- algorithmObject: s, ok := v.(*goja.Object) (crypto.go:147) ---
//
// The only existing importKey coverage (TestCryptoAlgorithmArgVariants in
// crypto_test.go) passes a plain STRING algorithm ('HMAC'), which only ever
// exercises algorithmObject's else branch (ok == false). The object branch
// (ok == true), the only path that copies "hash" through onto the returned
// key.algorithm, was never exercised by any test — a real algorithm object
// distinguishes the two branches cleanly: the string branch never sets
// "hash" at all.
func TestCryptoImportKeyWithObjectAlgorithmCopiesNameAndHash(t *testing.T) {
	_, logs, res := runJS(t, page(`
		var enc = new TextEncoder();
		crypto.subtle.importKey('raw', enc.encode('k'), {name: 'HMAC', hash: 'SHA-256'}, false, ['sign']).then(function(k) {
			console.log('name=' + k.algorithm.name);
			console.log('hash=' + k.algorithm.hash);
		});
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "name=HMAC", "hash=SHA-256")
}
