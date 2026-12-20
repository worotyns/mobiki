// Small client-side translation helper for the editor bundle. Labels come
// from the page's <script type="application/json" id="i18n"> payload, which
// the server builds from the active YAML catalog.

export function createTranslator(dict) {
  const messages = dict && typeof dict === 'object' ? dict : {};
  return function t(key, fallback, vars) {
    let text =
      Object.prototype.hasOwnProperty.call(messages, key) && typeof messages[key] === 'string'
        ? messages[key]
        : fallback !== undefined && fallback !== null
          ? String(fallback)
          : String(key);
    if (vars && typeof vars === 'object') {
      text = text.replace(/\{(\w+)\}/g, (match, name) =>
        Object.prototype.hasOwnProperty.call(vars, name) ? String(vars[name]) : match,
      );
    }
    return text;
  };
}

export function readPageI18n(doc) {
  try {
    const target = doc || (typeof document !== 'undefined' ? document : null);
    if (!target || typeof target.getElementById !== 'function') return {};
    const el = target.getElementById('i18n');
    if (!el || !el.textContent) return {};
    const parsed = JSON.parse(el.textContent);
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? parsed : {};
  } catch {
    return {};
  }
}

export function pageTranslator(doc) {
  return createTranslator(readPageI18n(doc));
}
