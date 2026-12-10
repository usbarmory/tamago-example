// Copyright (c) The TamaGo Authors. All Rights Reserved.
//
// Use of this source code is governed by the license
// that can be found in the LICENSE file.

package cmd

import (
	"bytes"
	"crypto/mlkem"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/usbarmory/tamago-example/shell"
)

func init() {
	shell.Add(shell.Cmd{
		Name:    "pqkem",
		Args:    1,
		Pattern: regexp.MustCompile(`^pqkem (\d+)`),
		Syntax:  "<sec>",
		Help:    "benchmark post-quantum ML-KEM",
		Fn:      kemCmd,
	})
}

func kemCmd(_ *shell.Interface, arg []string) (res string, err error) {
	sec, err := strconv.Atoi(arg[0])

	if err != nil {
		return "", fmt.Errorf("invalid duration, %v", err)
	}

	n := 0
	start := time.Now()
	duration := time.Duration(sec) * time.Second

	for time.Since(start) < duration {
		if _, err = kemRoundTrip(); err != nil {
			return
		}

		n++
	}

	return fmt.Sprintf("%d ml-kem-768 roundtrips in %s", n, time.Since(start)), nil
}

func kemTest() (tag string, res string) {
	tag = "post-quantum KEM"
	start := time.Now()

	dk, err := kemRoundTrip()

	if err != nil {
		return tag, err.Error()
	}

	res += fmt.Sprintf("ml-kem-768 %x\n", dk.Bytes()[0:32])
	res += fmt.Sprintf("           %x\n", dk.Bytes()[32:])
	res += fmt.Sprintf("done (%s)", time.Since(start))

	return
}

func kemRoundTrip() (dk *mlkem.DecapsulationKey768, err error) {
	if dk, err = mlkem.GenerateKey768(); err != nil {
		return
	}

	ek := dk.EncapsulationKey()
	Ke, c := ek.Encapsulate()
	Kd, err := dk.Decapsulate(c)

	if err != nil {
		return
	}

	if !bytes.Equal(Ke, Kd) {
		return nil, errors.New("Ke != Kd")
	}

	dk1, err := mlkem.GenerateKey768()

	if err != nil {
		return
	}

	if bytes.Equal(ek.Bytes(), dk1.EncapsulationKey().Bytes()) {
		return nil, errors.New("ek == ek1")
	}

	if bytes.Equal(dk.Bytes(), dk1.Bytes()) {
		return nil, errors.New("dk == dk1")
	}

	dk2, err := mlkem.NewDecapsulationKey768(dk.Bytes())

	if err != nil {
		return
	}

	if !bytes.Equal(dk.Bytes(), dk2.Bytes()) {
		return nil, errors.New("dk != dk2")
	}

	return
}
