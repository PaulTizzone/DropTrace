/* The Viewer in the browser: a file system in memory for DropTrace built for
   WebAssembly. Go's own loader (wasm_exec.js) uses globalThis.fs when there
   is one, with Node's names; only what Go calls is here. The logs opened are
   unpacked into it, and it goes with the page. */
"use strict";
(function () {
  const O = { O_WRONLY: 1, O_RDWR: 2, O_CREAT: 64, O_EXCL: 128, O_TRUNC: 512, O_APPEND: 1024, O_DIRECTORY: 65536 };
  const DIR = 0o040000, FILE = 0o100000;
  let ino = 0;
  const node = (type, mode) => ({ type, mode: mode & 0o777, ino: ++ino, mtime: Date.now(), names: type === DIR ? new Map() : null, data: new Uint8Array(0), size: 0 });
  const root = node(DIR, 0o755);
  const open = new Map(); // descriptor -> {n, pos, append}
  let nextFd = 3;         // 0 to 2 are the console's

  const fail = code => { const e = new Error(code); e.code = code; return e; };
  const parts = path => {
    const out = [];
    for (const p of String(path).split("/")) {
      if (p === "..") out.pop();
      else if (p && p !== ".") out.push(p);
    }
    return out;
  };
  function find(path) {
    let n = root;
    for (const p of parts(path)) {
      if (n.type !== DIR) throw fail("ENOTDIR");
      n = n.names.get(p);
      if (!n) throw fail("ENOENT");
    }
    return n;
  }
  // The folder a path is in, and its name there.
  function place(path) {
    const ps = parts(path), name = ps.pop();
    if (!name) throw fail("EINVAL");
    const dir = find(ps.join("/"));
    if (dir.type !== DIR) throw fail("ENOTDIR");
    return [dir, name];
  }
  function file(fd) {
    const f = open.get(fd);
    if (!f) throw fail("EBADF");
    return f;
  }
  function resize(n, size) {
    if (size > n.data.length) {
      const grown = new Uint8Array(Math.max(size, Math.min(n.data.length * 2, n.data.length + (32 << 20)), 4096));
      grown.set(n.data.subarray(0, n.size));
      n.data = grown;
    } else if (size < n.size) n.data.fill(0, size, n.size);
    n.size = size;
  }
  const stat = n => ({ dev: 1, ino: n.ino, mode: n.type | n.mode, nlink: 1, uid: 0, gid: 0, rdev: 0, size: n.size, blksize: 4096, blocks: Math.ceil(n.size / 512),
    atimeMs: n.mtime, mtimeMs: n.mtime, ctimeMs: n.mtime, isDirectory: () => n.type === DIR });
  function remove(path, type) {
    const [dir, name] = place(path), n = dir.names.get(name);
    if (!n) throw fail("ENOENT");
    if (n.type !== type) throw fail(type === DIR ? "ENOTDIR" : "EISDIR");
    if (type === DIR && n.names.size) throw fail("ENOTEMPTY");
    dir.names.delete(name);
  }

  const calls = {
    open(path, flags, mode) {
      let n;
      try { n = find(path); } catch (e) {
        if (e.code !== "ENOENT" || !(flags & O.O_CREAT)) throw e;
        const [dir, name] = place(path);
        n = node(FILE, mode);
        dir.names.set(name, n);
        flags &= ~O.O_EXCL;
      }
      if (flags & O.O_CREAT && flags & O.O_EXCL) throw fail("EEXIST");
      if (flags & O.O_DIRECTORY && n.type !== DIR) throw fail("ENOTDIR");
      const writes = flags & (O.O_WRONLY | O.O_RDWR);
      if (writes && n.type === DIR) throw fail("EISDIR");
      if (writes && flags & O.O_TRUNC) resize(n, 0);
      const fd = nextFd++;
      open.set(fd, { n, pos: 0, append: !!(flags & O.O_APPEND), writes });
      return fd;
    },
    close(fd) {
      const f = file(fd);
      open.delete(fd);
      if (f.writes && f.n.data.length > f.n.size) f.n.data = f.n.data.slice(0, f.n.size); // give back the room it grew into
    },
    read(fd, buf, offset, length, position) {
      const f = file(fd), at = position === null ? f.pos : position;
      if (f.n.type === DIR) throw fail("EISDIR");
      const got = f.n.data.subarray(at, Math.min(at + length, f.n.size));
      buf.set(got, offset);
      if (position === null) f.pos += got.length;
      return got.length;
    },
    write(fd, buf, offset, length, position) {
      if (fd === 1 || fd === 2) { console.log(new TextDecoder().decode(buf.subarray(offset, offset + length)).trimEnd()); return length; }
      const f = file(fd);
      if (!f.writes) throw fail("EBADF");
      const at = position !== null ? position : f.append ? f.n.size : f.pos;
      if (at + length > f.n.size) resize(f.n, at + length);
      f.n.data.set(buf.subarray(offset, offset + length), at);
      f.n.mtime = Date.now();
      if (position === null) f.pos = at + length;
      return length;
    },
    ftruncate(fd, size) { resize(file(fd).n, size); },
    truncate(path, size) { resize(find(path), size); },
    fstat: fd => stat(file(fd).n),
    stat: path => stat(find(path)),
    lstat: path => stat(find(path)), // there are no links
    readdir(path) {
      const n = find(path);
      if (n.type !== DIR) throw fail("ENOTDIR");
      return [...n.names.keys()];
    },
    mkdir(path, mode) {
      const [dir, name] = place(path);
      if (dir.names.has(name)) throw fail("EEXIST");
      dir.names.set(name, node(DIR, mode));
    },
    unlink: path => remove(path, FILE),
    rmdir: path => remove(path, DIR),
    rename(from, to) {
      const [dir, name] = place(from), n = dir.names.get(name);
      if (!n) throw fail("ENOENT");
      const [dir2, name2] = place(to);
      dir.names.delete(name);
      dir2.names.set(name2, n);
    },
    chmod(path, mode) { find(path).mode = mode & 0o777; },
    fchmod(fd, mode) { file(fd).n.mode = mode & 0o777; },
    chown() {}, fchown() {}, lchown() {}, fsync() {},
    utimes(path, _atime, mtime) { find(path).mtime = mtime * 1000; },
    readlink() { throw fail("EINVAL"); }, link() { throw fail("EPERM"); }, symlink() { throw fail("EPERM"); },
  };

  // Node's way: the last argument is told (error, result).
  const fs = { constants: O, writeSync: (fd, buf) => calls.write(fd, buf, 0, buf.length, null) };
  for (const [name, fn] of Object.entries(calls)) {
    fs[name] = (...args) => {
      const done = args.pop();
      let r;
      try { r = fn(...args); } catch (e) { done(e.code ? e : fail("EIO")); return; }
      done(null, r);
    };
  }
  calls.mkdir("/tmp", 0o700);
  calls.mkdir("/open", 0o700);
  globalThis.fs = fs;
  // The page puts the file it opens in /open, without copying it.
  globalThis.dtPutFile = (name, bytes) => {
    const n = node(FILE, 0o600);
    n.data = bytes;
    n.size = bytes.length;
    find("/open").names.set(name, n);
    return "/open/" + name;
  };
})();
