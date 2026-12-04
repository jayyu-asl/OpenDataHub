(function () {
  "use strict";

  var FALLBACK_LANGUAGE = "en";

  function lookup(catalogue, key) {
    if (!catalogue || typeof catalogue !== "object") {
      return "";
    }
    if (!Object.prototype.hasOwnProperty.call(catalogue, key)) {
      return "";
    }
    var value = catalogue[key];
    if (typeof value !== "string" || value === "") {
      return "";
    }
    return value;
  }

  function translate(catalogues, language, key) {
    var active = lookup(catalogues ? catalogues[language] : null, key);
    if (active !== "") {
      return active;
    }
    var fallback = lookup(catalogues ? catalogues[FALLBACK_LANGUAGE] : null, key);
    if (fallback !== "") {
      return fallback;
    }
    return key;
  }

  globalThis.odhI18n = { translate: translate };
})();
