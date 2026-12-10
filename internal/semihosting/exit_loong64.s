// Copyright (c) The TamaGo Authors. All Rights Reserved.
//
// Use of this source code is governed by the license
// that can be found in the LICENSE file.

#define VIRT_GED_REG_ADDR 0x100E001C

// func sys_exit()
TEXT ·sys_exit(SB),$0
	MOVV	$VIRT_GED_REG_ADDR, R4
	MOVV	$0x34, R5	// SLP_EN | (S5 << 2)
	DBAR	$0
	MOVB	R5, (R4)
	DBAR	$0
	RET
