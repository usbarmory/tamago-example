// Copyright (c) The TamaGo Authors. All Rights Reserved.
//
// Use of this source code is governed by the license
// that can be found in the LICENSE file.

//go:build imx8mpevk || mx6ullevk || usbarmory

package cmd

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"fmt"
	"log"
	"math/big"
	"strings"

	"github.com/dustinxie/ecc"
)

const testVectorCAAM = "\x49\x3f\xb1\xe8\x7a\x39\x3f\x47\xe8\x3a\xc8\xa2\x27\xfd\x5b\x71\x92\x87\xdb\xad\x13\x2a\x9a\x8d\x8e\xe9\xbd\x3f\x76\x16\x7f\xcb"

func testHashCAAM(log *log.Logger) (err error) {
	sum256, err := CAAM.Sum256([]byte(testVectorSHAInput))

	if err != nil {
		return
	}

	if bytes.Compare(sum256[:], []byte(testVectorSHA)) != 0 {
		return fmt.Errorf("sum256:%x != testVector:%x", sum256, testVectorSHA)
	}

	log.Printf("FIPS 180-2 SHA256 %x", sum256)

	return
}

func testCipherCAAM(keySize int, log *log.Logger) (err error) {
	buf := bytes.Clone([]byte(testVectorInput))
	key := []byte(testVectorKey[keySize])
	iv := []byte(testVectorIV)

	if err = CAAM.Encrypt(buf, key, iv); err != nil {
		return
	}

	if bytes.Compare(buf, []byte(testVectorCipher[keySize])) != 0 {
		return fmt.Errorf("buf:%x != testVector:%x", buf, testVectorCipher[keySize])
	}

	log.Printf("NIST aes-%d cbc encrypt %x", keySize, buf)

	if err = CAAM.Decrypt(buf, key, iv); err != nil {
		return
	}

	if bytes.Compare(buf, []byte(testVectorInput)) != 0 {
		return fmt.Errorf("decrypt mismatch (%x)", buf)
	}

	log.Printf("NIST aes-%d cbc decrypt %x", keySize, buf)

	cmac, err := CAAM.SumAES([]byte(testVectorInput), key)

	if err != nil {
		return
	}

	if bytes.Compare(cmac[:], []byte(testVectorMAC[keySize])) != 0 {
		return fmt.Errorf("cmac:%x != testVector:%x", cmac, testVectorMAC[keySize])
	}

	log.Printf("NIST.3 aes-%d cmac %x", keySize, cmac)

	return
}

func leadingZeroKey(curve elliptic.Curve) (priv *ecdsa.PrivateKey, err error) {
	d := make([]byte, (curve.Params().BitSize+7)/8)

	// leave d[0] zero, the result is always below the group order
	if _, err = rand.Read(d[1:]); err != nil {
		return
	}

	if priv, err = ecdsa.ParseRawPrivateKey(curve, d); err == nil {
		return
	}

	// non-NIST curves (e.g. secp256k1)
	priv = &ecdsa.PrivateKey{D: new(big.Int).SetBytes(d)}
	priv.PublicKey.Curve = curve
	priv.PublicKey.X, priv.PublicKey.Y = curve.ScalarBaseMult(d)

	return priv, nil
}

func sign(name string, key *ecdsa.PrivateKey, size int, log *log.Logger) (err error) {
	hash := make([]byte, size)
	_, _ = rand.Read(hash)

	r, s, err := CAAM.Sign(key, hash, nil)

	if err != nil {
		return fmt.Errorf("%s: %v", name, err)
	}

	if !ecdsa.Verify(&key.PublicKey, hash, r, s) {
		return fmt.Errorf("invalid %s signature (hash:%d key:%d bits)", name, size*8, key.D.BitLen())
	}

	return
}

func testSignatureCAAM(log *log.Logger) (err error) {
	curves := []elliptic.Curve{
		elliptic.P256(),
		elliptic.P384(),
		elliptic.P521(),
		ecc.P256k1(),
	}

	// shorter hashes are left padded, longer ones truncated
	hashSizes := []int{
		sha256.Size,
		sha512.Size384,
		sha512.Size,
	}

	for _, curve := range curves {
		name := curve.Params().Name

		priv, err := ecdsa.GenerateKey(curve, rand.Reader)

		if err != nil {
			return fmt.Errorf("%s: %v", name, err)
		}

		zeroPriv, err := leadingZeroKey(curve)

		if err != nil {
			return fmt.Errorf("%s: %v", name, err)
		}

		for _, key := range []*ecdsa.PrivateKey{priv, zeroPriv} {
			for _, size := range hashSizes {
				if err = sign(name, key, size, log); err != nil {
					return err
				}
			}
		}

		log.Printf("ecdsa %s matches crypto/ecdsa", name)
	}

	return
}

func testKeyDerivationCAAM(log *log.Logger) (err error) {
	key := make([]byte, sha256.Size)

	if err = CAAM.DeriveKey([]byte(testDiversifier), key); err != nil {
		return
	}

	if bytes.Compare(key, make([]byte, len(key))) == 0 {
		return fmt.Errorf("derivedKey all zeros")
	}

	// if the SoC is secure booted we can only print the result
	if SNVS != nil && SNVS.Available() {
		log.Printf("OTPMK derived key %x", key)
		return
	}

	if strings.Compare(string(key), testVectorCAAM) != 0 {
		return fmt.Errorf("derivedKey:%x != testVector:%x", key, testVectorCAAM)
	}

	log.Printf("derived test key %x", key)

	return
}

func caamTest() (tag string, res string) {
	tag = "imx_caam"

	b := &strings.Builder{}
	l := log.New(b, "", 0)
	l.SetPrefix(log.Prefix())

	if CAAM == nil {
		l.Printf("unavailable")
		return tag, b.String()
	}

	if err := testHashCAAM(l); err != nil {
		l.Printf("hash error, %v", err)
	}

	for _, n := range []int{128, 192, 256} {
		if err := testCipherCAAM(n, l); err != nil {
			l.Printf("cipher error, %v", err)
		}
	}

	if err := testKeyDerivationCAAM(l); err != nil {
		l.Printf("key derivation error, %v", err)
	}

	if err := testSignatureCAAM(l); err != nil {
		l.Printf("signature error, %v", err)
	}

	return tag, b.String()
}
