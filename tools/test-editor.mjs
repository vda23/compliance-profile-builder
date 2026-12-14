import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import vm from "node:vm";

const editor = vm.createContext({
  localStorage: { getItem: () => null },
  document: { addEventListener() {} },
  console: { error() {} }
});
editor.window = editor;
const source = file => readFileSync("frontend/static/js/" + file, "utf8");
for (const file of ["core.js", "rules.js"]) vm.runInContext(source(file), editor);
const html = readFileSync("frontend/index.html", "utf8");
const version = vm.runInContext("APP_VERSION", editor);
const credit = `Designed by Kaspersky Presales Russia Team · v${version}`;
assert.equal(html.split(credit).length, 2);
assert(html.includes(`<footer class="app-credit" lang="en">${credit}</footer>`));
console.log("PASS: persistent editor credit matches the client version.");
let received;
editor.testHandler = value => { received = value; };
const input = `<test attr="x">&' текст`;
assert.equal(editor.escapeHtml(input), "&lt;test attr=&quot;x&quot;&gt;&amp;&#39; текст");
const markup = editor.on("click", "testHandler", input);
assert(!markup.includes("<test"));
assert(markup.includes("&quot;"));
const target = {
  closest() { return this; },
  getAttribute(key) { return key === "data-click" ? this.handler : '["constructor"]'; },
  handler: "testHandler"
};
editor.dispatchUiEvent("click", {target});
assert.equal(received, "constructor");
target.handler = "unregistered";
editor.unregistered = () => assert.fail("unexpected global call");
editor.dispatchUiEvent("click", {target});
assert.equal(editor.nextXccdfId([{id:"p.39"}, {id:"pX83"}, {id:"p.10a"}], "p."), "p.40");
for (const file of readdirSync("frontend/static/js")) {
  for (const match of source(file).matchAll(/\bon\(["'](?:click|change|input)["'],\s*["'](\w+)["']/g)) {
    assert(readdirSync("frontend/static/js").some(f => source(f).includes("function " + match[1] + "(")), match[1]);
  }
}
console.log("PASS: escaped editor values, registered handlers and literal XCCDF prefixes.");
