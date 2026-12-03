(function () {
  "use strict";

  var SESSION_ENDPOINT = "/api/v1/session";
  var CSRF_HEADER = "X-CSRF-Token";
  var LANGUAGES = ["en", "zh"];
  var DEFAULT_LANGUAGE = "en";
  var PANELS = ["sign-in-panel", "session-panel", "lock-panel"];
  var LOCK_CODES = ["session_locked", "session_expired"];
  var CSRF_CODES = ["csrf_invalid"];
  var SIGN_IN_CODES = ["unauthorized", "token_revoked", "bootstrap_required"];

  var state = {
    csrfToken: "",
    language: DEFAULT_LANGUAGE,
    catalogues: {},
    session: null,
    lockedCode: "",
    noticeKey: ""
  };

  function text(key) {
    return globalThis.odhI18n.translate(state.catalogues, state.language, key);
  }

  function element(id) {
    return document.getElementById(id);
  }

  function showPanel(visible) {
    PANELS.forEach(function (id) {
      element(id).hidden = id !== visible;
    });
  }

  function formatTime(value) {
    if (!value) {
      return text("shell.not_applicable");
    }
    var locale = state.language === "zh" ? "zh-CN" : "en-GB";
    return new Date(value).toLocaleString(locale);
  }

  function render() {
    document.documentElement.setAttribute("lang", state.language);
    document.querySelectorAll("[data-i18n]").forEach(function (node) {
      node.textContent = text(node.getAttribute("data-i18n"));
    });
    if (state.session) {
      element("identity").textContent = state.session.display_name || state.session.identity || "";
      element("idle-expires").textContent = formatTime(state.session.idle_expires_at);
      element("absolute-expires").textContent = formatTime(state.session.absolute_expires_at);
    }
    element("lock-message").textContent = state.lockedCode === "" ? "" : text(state.lockedCode);
    var notice = element("notice");
    notice.textContent = state.noticeKey === "" ? "" : text(state.noticeKey);
    notice.hidden = state.noticeKey === "";
  }

  async function request(method, path, payload, stateChanging) {
    var headers = { Accept: "application/json" };
    if (payload !== null) {
      headers["Content-Type"] = "application/json";
    }
    if (stateChanging && state.csrfToken !== "") {
      headers[CSRF_HEADER] = state.csrfToken;
    }
    var options = { method: method, headers: headers, credentials: "same-origin" };
    if (payload !== null) {
      options.body = JSON.stringify(payload);
    }
    var response = await fetch(path, options);
    var body = null;
    try {
      body = await response.json();
    } catch (error) {
      body = null;
    }
    return { ok: response.ok, status: response.status, body: body === null ? {} : body };
  }

  function codeOf(result) {
    if (result.body.error && typeof result.body.error.code === "string") {
      return result.body.error.code;
    }
    return "internal";
  }

  function failWith(code) {
    if (LOCK_CODES.indexOf(code) >= 0) {
      state.session = null;
      state.csrfToken = "";
      state.lockedCode = code;
      state.noticeKey = "";
      showPanel("lock-panel");
      render();
      return;
    }
    if (CSRF_CODES.indexOf(code) >= 0) {
      state.session = null;
      state.csrfToken = "";
      state.lockedCode = "";
      state.noticeKey = code;
      showPanel("sign-in-panel");
      render();
      return;
    }
    if (SIGN_IN_CODES.indexOf(code) >= 0) {
      state.session = null;
      state.csrfToken = "";
      state.lockedCode = "";
      state.noticeKey = code;
      showPanel("sign-in-panel");
      render();
      return;
    }
    state.noticeKey = code;
    render();
  }

  function showSession(session) {
    state.session = session;
    state.lockedCode = "";
    state.noticeKey = "";
    showPanel("session-panel");
    render();
  }

  async function refreshSession() {
    var result = await request("GET", SESSION_ENDPOINT, null, false);
    if (!result.ok) {
      failWith(codeOf(result));
      return;
    }
    showSession(result.body);
  }

  async function signIn(username, password) {
    var result = await request("POST", SESSION_ENDPOINT, { username: username, password: password }, false);
    if (!result.ok) {
      failWith(codeOf(result));
      return;
    }
    state.csrfToken = typeof result.body.csrf_token === "string" ? result.body.csrf_token : "";
    await refreshSession();
  }

  async function signOut() {
    var result = await request("DELETE", SESSION_ENDPOINT, null, true);
    if (!result.ok) {
      failWith(codeOf(result));
      return;
    }
    state.session = null;
    state.csrfToken = "";
    state.lockedCode = "";
    state.noticeKey = "";
    showPanel("sign-in-panel");
    render();
  }

  async function loadCatalogues() {
    var loaded = {};
    for (var index = 0; index < LANGUAGES.length; index += 1) {
      var language = LANGUAGES[index];
      var response = await fetch("i18n/" + language + ".json", { headers: { Accept: "application/json" } });
      if (!response.ok) {
        throw new Error("catalogue unavailable");
      }
      loaded[language] = await response.json();
    }
    state.catalogues = loaded;
  }

  function bind() {
    element("sign-in-form").addEventListener("submit", function (event) {
      event.preventDefault();
      signIn(element("username").value, element("password").value);
    });
    element("sign-out").addEventListener("click", function () {
      signOut();
    });
    element("sign-in-again").addEventListener("click", function () {
      state.lockedCode = "";
      state.noticeKey = "";
      showPanel("sign-in-panel");
      render();
    });
    document.querySelectorAll("[data-language]").forEach(function (button) {
      button.addEventListener("click", function () {
        state.language = button.getAttribute("data-language");
        render();
      });
    });
  }

  async function start() {
    bind();
    await loadCatalogues();
    render();
    var result = await request("GET", SESSION_ENDPOINT, null, false);
    if (result.ok) {
      showSession(result.body);
      return;
    }
    if (codeOf(result) !== "unauthorized") {
      failWith(codeOf(result));
    }
  }

  start().catch(function () {
    state.noticeKey = "internal";
    showPanel("sign-in-panel");
    render();
  });
})();
