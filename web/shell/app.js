(function () {
  "use strict";

  var SESSION_ENDPOINT = "/api/v1/session";
  var CSRF_HEADER = "X-CSRF-Token";
  var LANGUAGES = ["en", "zh"];
  var DEFAULT_LANGUAGE = "en";
  var LANGUAGE_KEY = "odh.shell.language";
  var PANELS = ["sign-in-panel", "session-panel", "lock-panel"];
  var NOTICE_TARGETS = [
    { codes: ["session_locked", "session_expired"], target: "lock-panel" },
    { codes: ["csrf_invalid", "unauthorized", "token_revoked", "bootstrap_required"], target: "sign-in-panel" }
  ];

  var state = {
    csrfToken: "",
    language: storedLanguage(),
    catalogues: {},
    session: null,
    lockedCode: "",
    noticeKey: ""
  };

  function languageStorage() {
    try {
      return globalThis.localStorage;
    } catch (error) {
      return null;
    }
  }

  function storedLanguage() {
    var storage = languageStorage();
    var stored = storage ? storage.getItem(LANGUAGE_KEY) : null;
    return LANGUAGES.indexOf(stored) >= 0 ? stored : DEFAULT_LANGUAGE;
  }

  function noticeTarget(code) {
    for (var index = 0; index < NOTICE_TARGETS.length; index += 1) {
      if (NOTICE_TARGETS[index].codes.indexOf(code) >= 0) {
        return NOTICE_TARGETS[index].target;
      }
    }
    return "";
  }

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
    var target = noticeTarget(code);
    if (target === "") {
      state.noticeKey = code;
      render();
      return;
    }
    state.session = null;
    state.csrfToken = "";
    state.lockedCode = target === "lock-panel" ? code : "";
    state.noticeKey = target === "lock-panel" ? "" : code;
    showPanel(target);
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

  function chooseLanguage(language) {
    state.language = language;
    var storage = languageStorage();
    if (storage) {
      storage.setItem(LANGUAGE_KEY, language);
    }
    render();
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
        chooseLanguage(button.getAttribute("data-language"));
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
