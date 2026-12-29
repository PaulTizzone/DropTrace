// Starts the built Configurator's WebAssembly in Node and checks its answers
// (CI runs it after configurator/build.sh). Usage: node smoke-test.js DIR
"use strict";
const fs = require("fs");
const path = require("path");
const assert = require("assert");
const dir = path.resolve(process.argv[2] || "dist/configurator");
require(path.join(dir, "wasm_exec.js"));
const ask = (op, body) => JSON.parse(dtConf.call(op, JSON.stringify(body)));
const call = r => { assert(!r.error, r.error); return r; };

globalThis.dtConfReady = () => {
  // A file in another format is refused (before v1.0 there are no upgrades).
  assert((ask("load", { files: { "droptrace.conf": 'TARGETS="1.1.1.1 One"\n' } })).error, "a file with no CONFIG_VERSION was read");

  // A file with a password in the clear, and a secrets.conf.
  const p = call(ask("load", { files: {
    "droptrace.conf": 'CONFIG_VERSION="1"\nTARGETS="1.1.1.1 One"\nWEB_PASSWORD="hunter2"\nWEB_PORT="443"\nWEB_USER="me"\n',
    "secrets.conf": 'WEBHOOK_URL="https://example.com/hook"\n',
  } }));
  assert.deepStrictEqual(p.errors, {}, "the loaded file has problems: " + JSON.stringify(p.errors));
  assert(!("WEB_PASSWORD" in p.values) && !("WEBHOOK_URL" in p.values) && !("WEB_PASSWORD_HASH" in p.values), "a secret reached the page");
  assert.strictEqual(p.values.TARGETS, "1.1.1.1 One");

  const bad = call(ask("check", { files: p.text, values: Object.assign({}, p.values, { PING_EVERY: "x" }) }));
  assert(bad.errors.PING_EVERY && !bad.ok, "a bad setting passed");
  assert(ask("rule", { key: "EVENT_X", value: "nonsense" }).error, "a bad rule passed");

  const out = call(ask("output", { files: p.text, values: Object.assign({}, p.values, { KEEP_DAYS: "30" }), profile: "office" }));
  const files = Object.fromEntries(out.files.map(f => [f.name, f.text]));
  assert(/^CONFIG_VERSION="\d+"$/m.test(files["droptrace.conf"]), "no CONFIG_VERSION");
  assert(/^KEEP_DAYS="30"$/m.test(files["droptrace.conf"]), "change missing");
  assert(!/hunter2|example\.com\/hook/.test(out.files.map(f => f.text).join("\n")), "a secret reached the output");
  assert.strictEqual(out.linux, "/etc/droptrace/profiles/office");
  assert(ask("output", { files: {}, values: {}, profile: "../etc" }).error, "a bad profile name passed");
  assert(!/hunter2|example\.com\/hook/.test(JSON.stringify(p)), "a secret came back to the page");
  assert(/DT_KEEP_DAYS: "30"/.test(files["docker-compose.yml"]), "compose file lacks the change");

  console.log("Configurator OK (DropTrace " + dtConf.version + ")");
  process.exit(0);
};
const go = new Go();
// A failed check panics in Go, which only warns of its exit code: fail with it.
go.exit = code => { console.error("the Configurator stopped (exit code " + code + ")"); process.exit(code || 1); };
WebAssembly.instantiate(fs.readFileSync(path.join(dir, "droptrace.wasm")), go.importObject).then(r => go.run(r.instance));
setTimeout(() => { console.error("the Configurator didn't start"); process.exit(1); }, 30000).unref();
