// WebKit has no public console delegate. Forward diagnostics only when the
// host opted in. Keep the original console methods and their return values.
(() => {
  if (!/^https?:$/.test(location.protocol)) return;
  const send = (level, text, source, line) => {
    const detail = JSON.stringify({
      level, text: text.slice(0, 4097), source: (source || "").slice(0, 4097), line: line || 0
    });
    window.dispatchEvent(new CustomEvent("shell:console", { detail }));
  };
  for (const level of ["debug", "log", "info", "warn", "error", "assert"]) {
    const original = console[level];
    console[level] = function (...args) {
      const result = Reflect.apply(original, this, args);
      if (!args.length || (level === "assert" && args.shift())) return result;
      try {
        const frame = new Error().stack?.match(/@(https?:\/\/[^\n]+):(\d+):\d+$/m);
        const text = args.map(value => {
          try { return String(value); } catch { return "[object]"; }
        }).join(" ");
        send(level, text, frame?.[1], Number(frame?.[2]));
      } catch {}
      return result;
    };
  }
  addEventListener("error", event => {
    if (event.message) send("error", String(event.error || event.message), event.filename, event.lineno);
  });
  addEventListener("unhandledrejection", event => {
    send("error", String(event.reason), location.href, 0);
  });
})();
