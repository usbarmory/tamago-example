// Copyright (c) The TamaGo Authors. All Rights Reserved.
//
// Use of this source code is governed by the license
// that can be found in the LICENSE file.

// Web Worker running the GOOS=js GOARCH=wasm build of tamago-example.
//
// Running Go off the main thread keeps the page responsive while Go code is
// busy. Standard input and output are attached to the page terminal through
// the file system hooks of wasm_exec.js, so that the Go code can use
// os.Stdin/os.Stdout as it would use a UART console on bare metal.

importScripts("wasm_exec.js", "fs.js");

const encoder = new TextEncoder();
const fs = globalThis.fs;

const input = [];
const readers = [];

function drain() {
	while (readers.length > 0 && input.length > 0) {
		const r = readers.shift();
		const chunk = input[0];
		const n = Math.min(chunk.length, r.length);

		r.buffer.set(chunk.subarray(0, n), r.offset);

		if (n < chunk.length) {
			input[0] = chunk.subarray(n);
		} else {
			input.shift();
		}

		r.callback(null, n);
	}
}

const writeSync = fs.writeSync;
const write = fs.write;
const read = fs.read;

fs.writeSync = function (fd, buf) {
	if (fd === 1 || fd === 2) {
		// copy as buf may be a view of the wasm memory
		postMessage({ type: "output", data: buf.slice() });
		return buf.length;
	}

	return writeSync.call(this, fd, buf);
};

fs.write = function (fd, buf, offset, length, position, callback) {
	if (fd === 1 || fd === 2) {
		callback(null, fs.writeSync(fd, buf.subarray(offset, offset + length)));
		return;
	}

	write.call(this, fd, buf, offset, length, position, callback);
};

fs.read = function (fd, buffer, offset, length, position, callback) {
	if (fd === 0) {
		readers.push({ buffer, offset, length, callback });
		drain();
		return;
	}

	read.call(this, fd, buffer, offset, length, position, callback);
};

onmessage = (e) => {
	switch (e.data.type) {
	case "input":
		input.push(encoder.encode(e.data.data));
		drain();
		break;
	case "start":
		start(e.data.url, e.data.argv || [], e.data.env || {});
		break;
	}
};

async function start(url, argv, env) {
	const go = new Go();
	let code = 0;

	go.argv = [url].concat(argv);
	go.env = Object.assign({}, go.env, env);
	go.exit = (c) => { code = c; };

	try {
		const res = await fetch(url);

		if (!res.ok) {
			throw new Error(`${url}: ${res.status} ${res.statusText}`);
		}

		const { instance } = await WebAssembly.instantiate(await res.arrayBuffer(), go.importObject);
		postMessage({ type: "running" });
		await go.run(instance);
		postMessage({ type: "exit", code });
	} catch (err) {
		postMessage({ type: "error", message: String(err) });
	}
}
