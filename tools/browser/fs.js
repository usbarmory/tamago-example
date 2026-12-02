// Copyright (c) The TamaGo Authors. All Rights Reserved.
//
// Use of this source code is governed by the license
// that can be found in the LICENSE file.

// In-memory file system for GOOS=js GOARCH=wasm within a browser.
//
// The wasm_exec.js loader expects a Node.js like `fs` global, which in
// browsers is stubbed out with ENOSYS errors. This file replaces the stub with
// a volatile in-memory file system that mirrors the GOOS=tamago one, including
// its default /dev and /tmp entries, so that file operations behave as they
// do on bare metal.
//
// Standard input/output (fds 0-2) are handled by the console in worker.js.

(() => {
	const S_IFCHR = 0o020000;
	const S_IFDIR = 0o040000;
	const S_IFREG = 0o100000;

	// Linux values, passed by the Go runtime to open()
	const constants = {
		O_RDONLY: 0, O_WRONLY: 1, O_RDWR: 2,
		O_CREAT: 0o100, O_EXCL: 0o200, O_TRUNC: 0o1000,
		O_APPEND: 0o2000, O_DIRECTORY: 0o200000,
	};

	let inodes = 1;
	let cwd = "/";

	function error(code) {
		const err = new Error(code);
		err.code = code;
		return err;
	}

	function newNode(mode, props) {
		const t = Date.now();
		return Object.assign({ ino: inodes++, mode, atime: t, mtime: t, ctime: t }, props);
	}

	const newDir = (perm) => newNode(S_IFDIR | perm, { children: new Map() });
	const newFile = (perm) => newNode(S_IFREG | perm, { data: new Uint8Array(0), size: 0 });
	const newDev = (perm, dev) => newNode(S_IFCHR | perm, { dev });

	const root = newDir(0o755);

	function components(path) {
		const out = [];

		if (!path.startsWith("/")) {
			path = cwd + "/" + path;
		}

		for (const p of path.split("/")) {
			if (p === "" || p === ".") {
				continue;
			} else if (p === "..") {
				out.pop();
			} else {
				out.push(p);
			}
		}

		return out;
	}

	function lookup(path) {
		let node = root;

		for (const name of components(path)) {
			if (!node.children) {
				throw error("ENOTDIR");
			}

			node = node.children.get(name);

			if (!node) {
				throw error("ENOENT");
			}
		}

		return node;
	}

	// returns the parent directory node and the entry name of path
	function parent(path) {
		const parts = components(path);
		const name = parts.pop();

		if (name === undefined) {
			throw error("EEXIST");
		}

		const dir = lookup("/" + parts.join("/"));

		if (!dir.children) {
			throw error("ENOTDIR");
		}

		return [dir, name];
	}

	function stat(node) {
		const size = node.data ? node.size : 0;

		return {
			dev: 1, ino: node.ino, mode: node.mode, nlink: 1,
			uid: 0, gid: 0, rdev: 0, size,
			blksize: 4096, blocks: Math.ceil(size / 512),
			atimeMs: node.atime, mtimeMs: node.mtime, ctimeMs: node.ctime,
			isDirectory: () => !!node.children,
		};
	}

	function resize(node, size) {
		if (size > node.data.length) {
			const data = new Uint8Array(Math.max(size, node.data.length * 2));
			data.set(node.data.subarray(0, node.size));
			node.data = data;
		} else if (size < node.size) {
			node.data.fill(0, size, node.size);
		}

		node.size = size;
		node.mtime = Date.now();
	}

	// open file descriptors, 0-2 are reserved for the console
	const fds = new Map();
	let nextFD = 3;

	function file(fd) {
		const f = fds.get(fd);

		if (!f) {
			throw error("EBADF");
		}

		return f;
	}

	// devices

	const devNull = {
		read: () => 0,
		write: (buf) => buf.length,
	};

	const devZero = {
		read: (buf) => { buf.fill(0); return buf.length; },
		write: (buf) => buf.length,
	};

	const devRandom = {
		read: (buf) => {
			for (let i = 0; i < buf.length; i += 65536) {
				crypto.getRandomValues(buf.subarray(i, i + 65536));
			}

			return buf.length;
		},
		write: (buf) => buf.length,
	};

	const dev = newDir(0o555);
	root.children.set("dev", dev);
	root.children.set("tmp", newDir(0o777));
	dev.children.set("null", newDev(0o666, devNull));
	dev.children.set("random", newDev(0o444, devRandom));
	dev.children.set("urandom", newDev(0o444, devRandom));
	dev.children.set("zero", newDev(0o666, devZero));

	// Node.js like asynchronous API, as used by syscall/fs_js.go

	function call(callback, fn) {
		let res;

		try {
			res = fn();
		} catch (err) {
			if (err.code === undefined) {
				throw err;
			}

			callback(err);
			return;
		}

		callback(null, res);
	}

	const ops = {
		constants,

		open(path, flags, perm, callback) {
			call(callback, () => {
				const access = flags & 3;
				let created = false;
				let node;

				try {
					node = lookup(path);
				} catch (err) {
					if (err.code !== "ENOENT" || !(flags & constants.O_CREAT)) {
						throw err;
					}

					const [dir, name] = parent(path);
					node = newFile(perm & 0o7777);
					dir.children.set(name, node);
					dir.mtime = Date.now();
					created = true;
				}

				if ((flags & constants.O_CREAT) && (flags & constants.O_EXCL) && !created) {
					throw error("EEXIST");
				}

				if (node.children && access !== constants.O_RDONLY) {
					throw error("EISDIR");
				}

				if ((flags & constants.O_DIRECTORY) && !node.children) {
					throw error("ENOTDIR");
				}

				if ((flags & constants.O_TRUNC) && node.data && access !== constants.O_RDONLY) {
					resize(node, 0);
				}

				const fd = nextFD++;
				fds.set(fd, { node, flags, pos: 0 });

				return fd;
			});
		},

		close(fd, callback) {
			call(callback, () => { file(fd); fds.delete(fd); });
		},

		read(fd, buffer, offset, length, position, callback) {
			call(callback, () => {
				const f = file(fd);
				const node = f.node;
				const buf = buffer.subarray(offset, offset + length);

				if (node.dev) {
					return node.dev.read(buf);
				}

				if (node.children) {
					throw error("EISDIR");
				}

				const pos = position === null ? f.pos : position;
				const n = Math.max(0, Math.min(length, node.size - pos));

				buf.set(node.data.subarray(pos, pos + n));
				node.atime = Date.now();

				if (position === null) {
					f.pos += n;
				}

				return n;
			});
		},

		write(fd, buffer, offset, length, position, callback) {
			call(callback, () => {
				const f = file(fd);
				const node = f.node;
				const buf = buffer.subarray(offset, offset + length);

				if ((f.flags & 3) === constants.O_RDONLY) {
					throw error("EBADF");
				}

				if (node.dev) {
					return node.dev.write(buf);
				}

				let pos = position === null ? f.pos : position;

				if (f.flags & constants.O_APPEND) {
					pos = node.size;
				}

				if (pos + length > node.size) {
					resize(node, pos + length);
				}

				node.data.set(buf, pos);
				node.mtime = Date.now();

				if (position === null) {
					f.pos = pos + length;
				}

				return length;
			});
		},

		writeSync(fd, buf) {
			let n = 0;
			ops.write(fd, buf, 0, buf.length, null, (err, res) => {
				if (err) throw err;
				n = res;
			});
			return n;
		},

		fstat(fd, callback) {
			call(callback, () => stat(file(fd).node));
		},

		stat(path, callback) {
			call(callback, () => stat(lookup(path)));
		},

		lstat(path, callback) {
			call(callback, () => stat(lookup(path)));
		},

		mkdir(path, perm, callback) {
			call(callback, () => {
				const [dir, name] = parent(path);

				if (dir.children.has(name)) {
					throw error("EEXIST");
				}

				dir.children.set(name, newDir(perm & 0o7777));
				dir.mtime = Date.now();
			});
		},

		readdir(path, callback) {
			call(callback, () => {
				const node = lookup(path);

				if (!node.children) {
					throw error("ENOTDIR");
				}

				return Array.from(node.children.keys()).sort();
			});
		},

		unlink(path, callback) {
			call(callback, () => {
				const [dir, name] = parent(path);
				const node = dir.children.get(name);

				if (!node) {
					throw error("ENOENT");
				}

				if (node.children) {
					throw error("EISDIR");
				}

				dir.children.delete(name);
			});
		},

		rmdir(path, callback) {
			call(callback, () => {
				const [dir, name] = parent(path);
				const node = dir.children.get(name);

				if (!node) {
					throw error("ENOENT");
				}

				if (!node.children) {
					throw error("ENOTDIR");
				}

				if (node.children.size > 0) {
					throw error("ENOTEMPTY");
				}

				dir.children.delete(name);
			});
		},

		rename(from, to, callback) {
			call(callback, () => {
				const [src, srcName] = parent(from);
				const node = src.children.get(srcName);

				if (!node) {
					throw error("ENOENT");
				}

				const [dst, dstName] = parent(to);
				src.children.delete(srcName);
				dst.children.set(dstName, node);
			});
		},

		truncate(path, length, callback) {
			call(callback, () => {
				const node = lookup(path);

				if (!node.data) {
					throw error("EISDIR");
				}

				resize(node, length);
			});
		},

		ftruncate(fd, length, callback) {
			call(callback, () => {
				const node = file(fd).node;

				if (!node.data) {
					throw error("EINVAL");
				}

				resize(node, length);
			});
		},

		chmod(path, mode, callback) {
			call(callback, () => {
				const node = lookup(path);
				node.mode = (node.mode & ~0o7777) | (mode & 0o7777);
			});
		},

		fchmod(fd, mode, callback) {
			call(callback, () => {
				const node = file(fd).node;
				node.mode = (node.mode & ~0o7777) | (mode & 0o7777);
			});
		},

		utimes(path, atime, mtime, callback) {
			call(callback, () => {
				const node = lookup(path);
				node.atime = atime * 1000;
				node.mtime = mtime * 1000;
			});
		},

		chown(path, uid, gid, callback) { call(callback, () => { lookup(path); }); },
		fchown(fd, uid, gid, callback) { call(callback, () => { file(fd); }); },
		lchown(path, uid, gid, callback) { call(callback, () => { lookup(path); }); },
		fsync(fd, callback) { call(callback, () => { file(fd); }); },
		readlink(path, callback) { call(callback, () => { lookup(path); throw error("EINVAL"); }); },
		link(path, link, callback) { callback(error("ENOSYS")); },
		symlink(path, link, callback) { callback(error("ENOSYS")); },
	};

	// replace the wasm_exec.js stub in place, it might be referenced already
	Object.assign(globalThis.fs, ops);

	globalThis.process.cwd = () => cwd;
	globalThis.process.chdir = (path) => {
		if (!lookup(path).children) {
			throw error("ENOTDIR");
		}

		cwd = "/" + components(path).join("/");
	};
})();
