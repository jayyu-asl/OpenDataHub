package ui_test

import (
	"os/exec"
	"strings"
	"testing"
)

const shellProbe = `
const fs = require("node:fs");
const directory = process.argv[1];

const problems = [];
const calls = [];
const plan = [];

function makeNode(id) {
  return {
    id: id,
    textContent: "",
    hidden: false,
    value: "",
    attributes: {},
    listeners: {},
    getAttribute: function (name) {
      return Object.prototype.hasOwnProperty.call(this.attributes, name) ? this.attributes[name] : null;
    },
    setAttribute: function (name, value) {
      this.attributes[name] = value;
    },
    addEventListener: function (type, handler) {
      this.listeners[type] = handler;
    }
  };
}

const ids = ["sign-in-panel", "session-panel", "lock-panel", "identity", "idle-expires", "absolute-expires", "lock-message", "notice", "sign-in-form", "username", "password", "sign-out", "sign-in-again"];
const markup = fs.readFileSync(directory + "/index.html", "utf8");
const elements = {};
ids.forEach(function (id) {
  const node = makeNode(id);
  const tag = markup.match(new RegExp('id="' + id + '"[^>]*>'));
  node.hidden = Boolean(tag && / hidden[ >]/.test(tag[0]));
  elements[id] = node;
});

const translatable = [makeNode("title"), makeNode("heading")];
translatable[0].attributes["data-i18n"] = "shell.title";
translatable[1].attributes["data-i18n"] = "shell.sign_out";

const languages = [makeNode("en"), makeNode("zh")];
languages[0].attributes["data-language"] = "en";
languages[1].attributes["data-language"] = "zh";

const documentElement = makeNode("html");

const storageValues = {};
const storageWrites = [];

globalThis.localStorage = {
  getItem: function (key) {
    return Object.prototype.hasOwnProperty.call(storageValues, key) ? storageValues[key] : null;
  },
  setItem: function (key, value) {
    storageValues[key] = String(value);
    storageWrites.push({ key: key, value: String(value) });
  }
};

globalThis.document = {
  documentElement: documentElement,
  getElementById: function (id) {
    return elements[id];
  },
  querySelectorAll: function (selector) {
    return selector === "[data-i18n]" ? translatable : languages;
  }
};

function reply(status, body) {
  return {
    ok: status >= 200 && status < 300,
    status: status,
    json: async function () {
      return body;
    }
  };
}

globalThis.fetch = async function (path, options) {
  const method = options && options.method ? options.method : "GET";
  const headers = options && options.headers ? options.headers : {};
  calls.push({ path: path, method: method, headers: headers, body: options ? options.body : undefined });
  if (path.indexOf("i18n/") === 0) {
    return reply(200, JSON.parse(fs.readFileSync(directory + "/" + path, "utf8")));
  }
  const next = plan.shift();
  if (!next) {
    problems.push("unexpected request " + method + " " + path);
    return reply(500, {});
  }
  if (next.method !== method || next.path !== path) {
    problems.push("wanted " + next.method + " " + next.path + ", saw " + method + " " + path);
  }
  return reply(next.status, next.body);
};

function expect(method, path, status, body) {
  plan.push({ method: method, path: path, status: status, body: body });
}

function require_(condition, message) {
  if (!condition) {
    problems.push(message);
  }
}

async function settle() {
  for (let step = 0; step < 10; step += 1) {
    await new Promise(function (resolve) {
      setTimeout(resolve, 0);
    });
  }
}

function submit() {
  elements["sign-in-form"].listeners.submit({ preventDefault: function () {} });
}

function catalogue(language) {
  return JSON.parse(fs.readFileSync(directory + "/i18n/" + language + ".json", "utf8"));
}

(async function () {
  const english = catalogue("en");
  const chinese = catalogue("zh");
  const session = {
    identity: "administrator@example",
    display_name: "Administrator",
    idle_expires_at: "2026-12-04T10:00:00Z",
    absolute_expires_at: "2026-12-04T22:00:00Z"
  };

  new Function(fs.readFileSync(directory + "/i18n.js", "utf8"))();
  const appSource = fs.readFileSync(directory + "/app.js", "utf8");
  function loadShell() {
    new Function(appSource)();
  }

  loadShell();

  expect("GET", "/api/v1/session", 401, { error: { code: "unauthorized", severity: "error" } });
  await settle();
  require_(elements["sign-in-panel"].hidden === false, "the sign-in panel is hidden before sign-in");
  require_(elements["session-panel"].hidden === true, "the session panel is visible before sign-in");
  require_(elements["notice"].hidden === true, "the shell reports a notice on a first load");

  elements["username"].value = "administrator@example";
  elements["password"].value = "correct horse battery staple";
  expect("POST", "/api/v1/session", 201, { identity: "administrator@example", csrf_token: "csrf-1", idle_expires_at: session.idle_expires_at, absolute_expires_at: session.absolute_expires_at });
  expect("GET", "/api/v1/session", 200, session);
  submit();
  await settle();
  require_(elements["session-panel"].hidden === false, "the session panel is hidden after sign-in");
  require_(elements["identity"].textContent === "Administrator", "the identity is not rendered: " + elements["identity"].textContent);
  require_(translatable[0].textContent === english["shell.title"], "the shell is not translated on load");
  const signIn = calls.filter(function (call) {
    return call.method === "POST";
  })[0];
  require_(signIn && JSON.parse(signIn.body).username === "administrator@example", "sign-in does not post the credentials as JSON");

  expect("DELETE", "/api/v1/session", 200, { revoked: true });
  elements["sign-out"].listeners.click();
  await settle();
  const signOut = calls.filter(function (call) {
    return call.method === "DELETE";
  })[0];
  require_(signOut && signOut.path === "/api/v1/session", "sign-out does not delete the session");
  require_(signOut && signOut.headers["X-CSRF-Token"] === "csrf-1", "sign-out does not carry the CSRF token from memory");
  require_(elements["sign-in-panel"].hidden === false, "the sign-in panel is hidden after sign-out");

  expect("POST", "/api/v1/session", 201, { identity: "administrator@example", csrf_token: "csrf-2", idle_expires_at: session.idle_expires_at, absolute_expires_at: session.absolute_expires_at });
  expect("GET", "/api/v1/session", 200, session);
  submit();
  await settle();
  expect("DELETE", "/api/v1/session", 403, { error: { code: "csrf_invalid", severity: "error" } });
  elements["sign-out"].listeners.click();
  await settle();
  require_(elements["sign-in-panel"].hidden === false, "the CSRF refusal does not return to the sign-in panel");
  require_(elements["notice"].textContent === english["csrf_invalid"], "the CSRF refusal is not rendered from the catalogue: " + elements["notice"].textContent);

  expect("POST", "/api/v1/session", 201, { identity: "administrator@example", csrf_token: "csrf-3", idle_expires_at: session.idle_expires_at, absolute_expires_at: session.absolute_expires_at });
  expect("GET", "/api/v1/session", 401, { error: { code: "session_locked", severity: "error" } });
  submit();
  await settle();
  require_(elements["lock-panel"].hidden === false, "the lock panel is hidden after an idle lock");
  require_(elements["lock-message"].textContent === english["session_locked"], "the idle lock is not rendered from the catalogue: " + elements["lock-message"].textContent);
  require_(elements["session-panel"].hidden === true, "the session panel is visible after an idle lock");

  languages[1].listeners.click();
  require_(translatable[0].textContent === chinese["shell.title"], "the language toggle does not translate: " + translatable[0].textContent);
  require_(elements["lock-message"].textContent === chinese["session_locked"], "the language toggle does not re-render the lock message");
  require_(documentElement.attributes["lang"] === "zh", "the language toggle does not set the document language");
  require_(storageWrites.length === 1 && storageWrites[0].value === "zh", "the language toggle does not remember the choice: " + JSON.stringify(storageWrites));
  const languageKey = storageWrites.length > 0 ? storageWrites[0].key : "language";

  expect("GET", "/api/v1/session", 401, { error: { code: "unauthorized", severity: "error" } });
  loadShell();
  await settle();
  require_(documentElement.attributes["lang"] === "zh", "a fresh load does not restore the remembered language: " + documentElement.attributes["lang"]);
  require_(translatable[0].textContent === chinese["shell.title"], "a fresh load does not render the remembered language: " + translatable[0].textContent);

  storageValues[languageKey] = "fr";
  expect("GET", "/api/v1/session", 401, { error: { code: "unauthorized", severity: "error" } });
  loadShell();
  await settle();
  require_(documentElement.attributes["lang"] === "en", "an unknown stored language does not fall back to English: " + documentElement.attributes["lang"]);
  require_(translatable[0].textContent === english["shell.title"], "an unknown stored language is not rendered in English: " + translatable[0].textContent);

  if (problems.length > 0) {
    throw new Error(problems.join("; "));
  }
  console.log("ok");
})().catch(function (error) {
  console.error(error.message);
  process.exit(1);
});
`

func TestShellDrivesTheSessionContract(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("node is not on PATH: the shell is exercised with node, a test-time tool this repository already requires for scripts/check.sh")
	}

	output, err := exec.Command(node, "-e", shellProbe, shellDirectory).CombinedOutput()
	if err != nil {
		t.Fatalf("the shell does not drive the session contract: %v\n%s", err, output)
	}
	if !strings.Contains(string(output), "ok") {
		t.Fatalf("probe output = %s", output)
	}
}
