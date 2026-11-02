// Sail 资源库的 Markdown 预览。
//
// 对齐 Launcher 笔记的扩展预览:表格、任务列表、提示块、围栏、Mermaid、
// 网页嵌入、PDF/视频/音频、折叠、对齐、带样式的 ```table 围栏。
// 这里只读不写:不改源文、不编辑表格、不拖拽改尺寸。
// 正文先按块解析,文本节点写出去时才转义;原始 HTML 不会原样进页面。
// ```mermaid 只产生占位,真正画图在 app.js 里懒加载 mermaid,再经 DOMPurify 后插入。
// ```embed 的 iframe 不带 allow-same-origin,只放行 https 与本站 /api/raw。
(function (root) {
  "use strict";

  const CALLOUT_KINDS = ["note", "tip", "important", "warning", "caution"];
  const CALLOUT_RE = /^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*(.*)$/i;
  const FENCE_RE = /^([ \t]*)(`{3,}|~{3,})(.*)$/;
  const HEAD_RE = /^\s{0,3}(#{1,6})\s+(.*)$/;
  const HR_RE = /^\s*(-{3,}|\*{3,}|_{3,})\s*$/;
  const QUOTE_RE = /^>\s?/;
  const LIST_RE = /^(\s*)(?:([-*+])|(\d+)[.)])\s+(.*)$/;
  const TASK_RE = /^\[([ xX])\]\s*(.*)$/;
  const DETAILS_OPEN_RE = /^\s*<details(\s+open)?\s*>\s*$/i;
  const DETAILS_ONE_LINE_RE = /^\s*<details(\s+open)?\s*>\s*<summary>([\s\S]*?)<\/summary>\s*>?\s*$/i;
  const SUMMARY_RE = /^\s*<summary>([\s\S]*?)<\/summary>\s*$/i;
  const DETAILS_CLOSE_RE = /^\s*<\/details>\s*$/i;
  const ALIGN_OPEN_RE = /^\s*<([a-z][a-z0-9-]*)\s+align=["']?(left|center|right)["']?\s*>\s*$/i;
  const MAX_INLINE_DEPTH = 8;
  const MAX_BLOCK_DEPTH = 16;
  const INLINE_SRC =
    "(?<esc>\\\\(?<escChar>[\\\\`*_~[\\]()!#>+-.|]))|(?<bi>\\*\\*\\*(?!\\s)(?<biText>[\\s\\S]+?)(?<!\\s)\\*\\*\\*)|(?<b>\\*\\*(?!\\s)(?<bText>[\\s\\S]+?)(?<!\\s)\\*\\*)|(?<i>\\*(?!\\s)(?<iText>[^*\\n]+?)(?<!\\s)\\*)|(?<bi2>___(?!\\s)(?<bi2Text>[\\s\\S]+?)(?<!\\s)___)|(?<b2>__(?!\\s)(?<b2Text>[\\s\\S]+?)(?<!\\s)__)|(?<i2>(?<![\\p{L}\\p{N}])_(?!\\s)(?<i2Text>[^_\\n]+?)(?<!\\s)_(?![\\p{L}\\p{N}]))|(?<s>~~(?!\\s)(?<sText>[\\s\\S]+?)(?<!\\s)~~)|(?<sub>~(?!\\s)(?<subText>[^~\\n]+?)(?<!\\s)~)|(?<sup>\\^(?!\\s)(?<supText>[^^\\n]+?)(?<!\\s)\\^)|(?<c>`(?<cText>[^`]+)`)|(?<img>!\\[(?<imgAlt>[^\\]]*)\\]\\((?<imgUrl>[^)\\n]+?)\\))|(?<l>\\[(?<lText>[^\\]]+)\\]\\((?<lUrl>[^)\\n]+?)\\))|(?<auto><(?<autoUrl>https?:\\/\\/[^>\\s]+)>)|(?<mail><(?<mailAddr>[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\\.[A-Za-z]{2,})>)|(?<bare>https?:\\/\\/[^\\s<]+)";

  const HL_ALIAS = {
    "c++": "cpp", "c#": "csharp", "objective-c": "objectivec",
    sh: "bash", zsh: "bash", yml: "yaml", md: "markdown", text: "plaintext", txt: "plaintext",
  };

  const COPY_SVG = '<svg class="ico-copy" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="8" y="8" width="12" height="12" rx="2"/><path d="M4 16V6a2 2 0 0 1 2-2h10"/></svg><svg class="ico-check" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m5 12 5 5L20 7"/></svg>';
  const ZOOM_SVG = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" aria-hidden="true"><circle cx="11" cy="11" r="6.5"/><path d="M11 8.5v5M8.5 11h5M16 16l4 4"/></svg>';
  const CLOSE_SVG = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" aria-hidden="true"><path d="M7 7l10 10M17 7 7 17"/></svg>';
  const CALLOUT_SVG = {
    note: '<svg class="md-callout-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" aria-hidden="true"><circle cx="12" cy="12" r="8.5"/><path d="M12 11v5M12 8.2v.4"/></svg>',
    tip: '<svg class="md-callout-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M9 18h6M10 21h4"/><path d="M8 14a5 5 0 1 1 8 0c-.7.8-1.2 1.5-1.4 2.5h-5.2C9.2 15.5 8.7 14.8 8 14z"/></svg>',
    important: '<svg class="md-callout-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" aria-hidden="true"><circle cx="12" cy="12" r="8.5"/><path d="M12 8v5M12 16.2v.4"/></svg>',
    warning: '<svg class="md-callout-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 4.5 21 19.5H3z"/><path d="M12 10v4M12 16.6v.4"/></svg>',
    caution: '<svg class="md-callout-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" aria-hidden="true"><path d="M12 3.5 20.5 8v8L12 20.5 3.5 16V8z"/><path d="M12 8.5v5M12 16.2v.4"/></svg>',
  };

  function escapeHTML(s) {
    return String(s).replace(/[&<>"']/g, (c) => ({
      "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
    }[c]));
  }

  function labelsOf(opts) {
    const src = (opts && opts.labels) || {};
    return {
      note: src.note || "Note",
      tip: src.tip || "Tip",
      important: src.important || "Important",
      warning: src.warning || "Warning",
      caution: src.caution || "Caution",
      copy: src.copy || "Copy",
      zoom: src.zoom || "Zoom",
      close: src.close || "Close",
      diagramFailed: src.diagramFailed || "Couldn't draw this diagram",
      rendering: src.rendering || "Drawing diagram…",
    };
  }

  function splitDest(raw) {
    let s = String(raw || "").trim();
    if (!s) return "";
    if (s.startsWith("<")) {
      const end = s.indexOf(">");
      return end > 1 ? s.slice(1, end).trim() : s;
    }
    const titleAt = s.search(/\s+["']/);
    if (titleAt > 0) s = s.slice(0, titleAt);
    return s.trim();
  }

  // 只放行 http(s)、页内锚点,以及调用方解析出的本站文件地址。
  // javascript: / data: 即使调用方误返也不会写进 href。
  function safeHref(raw, resolveURL) {
    const dest = splitDest(raw);
    if (!dest || /[\u0000-\u001F\u007F]/.test(dest)) return null;
    if (/^(javascript|data|vbscript|file):/i.test(dest)) return null;
    if (dest.startsWith("//")) return null;
    if (dest.startsWith("#")) return dest;
    let resolved = null;
    if (/^https?:\/\//i.test(dest)) resolved = dest;
    else if (typeof resolveURL === "function") resolved = resolveURL(dest);
    if (typeof resolved !== "string" || !resolved || /[\u0000-\u001F\u007F]/.test(resolved)) return null;
    if (/^(javascript|data|vbscript|file):/i.test(resolved)) return null;
    if (resolved.startsWith("#")) return resolved;
    if (/^https?:\/\//i.test(resolved)) return resolved;
    if (resolved.startsWith("/api/raw/") || resolved.startsWith("/api/file?")) return resolved;
    return null;
  }

  function mediaKind(url) {
    const path = String(url).split("?")[0].split("#")[0];
    const ext = ((path.match(/\.([a-z0-9]+)$/i) || [])[1] || "").toLowerCase();
    if (["mp4", "webm", "ogv", "mov", "m4v"].includes(ext)) return "video";
    if (["mp3", "wav", "ogg", "oga", "flac", "aac", "m4a", "opus"].includes(ext)) return "audio";
    if (ext === "pdf") return "pdf";
    return "image";
  }

  function toolButton(act, title, svg) {
    const t = escapeHTML(title);
    return '<button type="button" class="md-tool" data-act="' + act + '" title="' + t + '" aria-label="' + t + '">' + svg + "</button>";
  }

  function renderInline(src, ctx, depth) {
    const text = String(src || "");
    if (!text) return "";
    if (depth > MAX_INLINE_DEPTH || text.length > 100000) return escapeHTML(text);
    const re = new RegExp(INLINE_SRC, "gu");
    let out = "";
    let last = 0;
    for (const m of text.matchAll(re)) {
      const index = m.index || 0;
      if (index > last) out += escapeHTML(text.slice(last, index));
      const g = m.groups || {};
      if (g.esc !== undefined) out += escapeHTML(g.escChar || "");
      else if (g.bi !== undefined) out += "<strong><em>" + renderInline(g.biText, ctx, depth + 1) + "</em></strong>";
      else if (g.b !== undefined) out += "<strong>" + renderInline(g.bText, ctx, depth + 1) + "</strong>";
      else if (g.i !== undefined) out += "<em>" + renderInline(g.iText, ctx, depth + 1) + "</em>";
      else if (g.bi2 !== undefined) out += "<strong><em>" + renderInline(g.bi2Text, ctx, depth + 1) + "</em></strong>";
      else if (g.b2 !== undefined) out += "<strong>" + renderInline(g.b2Text, ctx, depth + 1) + "</strong>";
      else if (g.i2 !== undefined) out += "<em>" + renderInline(g.i2Text, ctx, depth + 1) + "</em>";
      else if (g.s !== undefined) out += "<del>" + renderInline(g.sText, ctx, depth + 1) + "</del>";
      else if (g.sub !== undefined) out += "<sub>" + renderInline(g.subText, ctx, depth + 1) + "</sub>";
      else if (g.sup !== undefined) out += "<sup>" + renderInline(g.supText, ctx, depth + 1) + "</sup>";
      else if (g.c !== undefined) out += "<code>" + escapeHTML(g.cText || "") + "</code>";
      else if (g.img !== undefined) out += renderImage(g.imgAlt || "", g.imgUrl || "", ctx);
      else if (g.l !== undefined) out += renderLink(g.lText || "", g.lUrl || "", ctx, depth + 1);
      else if (g.auto !== undefined) out += renderAnchor(g.autoUrl || "", g.autoUrl || "");
      else if (g.mail !== undefined) out += renderAnchor("mailto:" + (g.mailAddr || ""), g.mailAddr || "");
      else if (g.bare !== undefined) out += renderBare(g.bare || "");
      else out += escapeHTML(m[0]);
      last = index + m[0].length;
    }
    if (last < text.length) out += escapeHTML(text.slice(last));
    return out;
  }

  function renderBare(raw) {
    let url = raw;
    let trailing = "";
    while (url.length > 8) {
      const ch = url[url.length - 1];
      if (!".,;:!?".includes(ch) && ch !== ")") break;
      if (ch === ")" && (url.split("(").length > url.split(")").length)) break;
      trailing = ch + trailing;
      url = url.slice(0, -1);
    }
    return renderAnchor(url, url) + escapeHTML(trailing);
  }

  function renderAnchor(href, text) {
    if (!/^https?:\/\//i.test(href) && !href.startsWith("mailto:")) return escapeHTML(text);
    return '<a href="' + escapeHTML(href) + '" target="_blank" rel="noopener noreferrer">' + escapeHTML(text) + "</a>";
  }

  function renderLink(text, url, ctx, depth) {
    const inner = renderInline(text, ctx, depth);
    const href = safeHref(url, ctx.resolveURL);
    if (!href) return inner;
    const blank = /^https?:\/\//i.test(href) || href.startsWith("/api/");
    const attrs = blank ? ' target="_blank" rel="noopener noreferrer"' : "";
    return '<a href="' + escapeHTML(href) + '"' + attrs + ">" + inner + "</a>";
  }

  function renderImage(alt, url, ctx) {
    const sized = splitMediaSize(alt);
    const href = safeHref(url, ctx.resolveURL);
    const label = (sized.alt || splitDest(url) || "").trim();
    if (!href) return '<span class="md-img-chip">' + escapeHTML(label || url) + "</span>";
    const kind = mediaKind(href);
    const style = mediaStyleAttr(sized.width, sized.height);
    const sizedCls = sized.width ? " sized" : "";
    if (kind === "video") {
      return '<span class="md-media-box' + sizedCls + '" data-kind="video"><video class="md-media" controls preload="metadata" playsinline src="' +
        escapeHTML(href) + '"' + style + "></video></span>";
    }
    if (kind === "audio") {
      return '<span class="md-media-box' + sizedCls + '" data-kind="audio"><audio class="md-media md-media-audio" controls preload="metadata" src="' +
        escapeHTML(href) + '"' + style + "></audio></span>";
    }
    if (kind === "pdf") {
      const title = escapeHTML(label || "PDF");
      return '<span class="md-media-box' + sizedCls + '" data-kind="pdf"><iframe class="md-media md-media-pdf" src="' +
        escapeHTML(href) + '" title="' + title + '" referrerpolicy="no-referrer"' + style + "></iframe></span>";
    }
    return '<span class="md-media-box' + sizedCls + '" data-kind="image"><img class="md-img" alt="' +
      escapeHTML(sized.alt) + '" src="' + escapeHTML(href) + '" referrerpolicy="no-referrer"' + style + "></span>";
  }

  function renderInlineLines(text, ctx) {
    const lines = String(text || "").split("\n");
    let out = "";
    for (let i = 0; i < lines.length; i++) {
      let line = lines[i];
      let br = false;
      if (/\\$/.test(line) && !/\\\\\$/.test(line)) { line = line.slice(0, -1); br = true; }
      else if (/ {2}$/.test(line)) { line = line.replace(/ +$/, ""); br = true; }
      out += renderInline(line, ctx, 0);
      if (i < lines.length - 1) out += br ? "<br>" : " ";
    }
    return out;
  }

  // 表格单元格里唯一认的 HTML 是 <br>(GFM 换行)。其余标签仍当文本。
  function renderCell(text, ctx) {
    return String(text || "").split(/<br\s*\/?>/i).map((part) => renderInline(part, ctx, 0)).join("<br>");
  }

  function splitRow(line) {
    let s = String(line || "").trim();
    if (s.startsWith("|")) s = s.slice(1);
    if (s.endsWith("|") && !s.endsWith("\\|")) s = s.slice(0, -1);
    return s.split(/(?<!\\)\|/).map((c) => c.trim().replace(/\\\|/g, "|"));
  }

  function isTableSep(line) {
    if (!line || !line.includes("|") || !line.includes("-")) return false;
    const cells = splitRow(line);
    return cells.length > 0 && cells.every((c) => /^:?-{3,}:?$/.test(c.replace(/\s/g, "")));
  }

  function isTableRow(line) {
    return !!line && line.includes("|") && !HEAD_RE.test(line);
  }

  function alignmentsOf(sep) {
    return splitRow(sep).map((cell) => {
      const s = cell.trim();
      const left = s.startsWith(":");
      const right = s.endsWith(":");
      if (left && right) return "center";
      if (right) return "right";
      if (left) return "left";
      return "";
    });
  }

  function fenceLang(info) {
    const first = String(info || "").trim().split(/\s+/)[0] || "";
    return first.replace(/^\{\.?/, "").replace(/\}$/, "").toLowerCase();
  }

  function fenceRest(info) {
    const trimmed = String(info || "").trim();
    const sp = trimmed.search(/\s/);
    return sp < 0 ? "" : trimmed.slice(sp + 1).trim();
  }

  function clampRange(n, min, max) {
    if (!Number.isFinite(n)) return 0;
    return Math.min(max, Math.max(min, Math.round(n)));
  }

  function fenceWidth(rest) {
    const m = /(?:^|\s)width=(\d{1,4})(?:\s|$)/.exec(rest || "");
    if (!m) return 0;
    return clampRange(Number(m[1]), 40, 2400);
  }

  const TABLE_BORDER_PX = { none: 0, thin: 1, medium: 2, thick: 3 };
  const COLOR_RE = /^(?:#(?:[0-9a-f]{3}|[0-9a-f]{6})|[a-z]{3,20})$/i;

  function parseSizeList(value, min, max) {
    const out = String(value || "").split(",").map((part) => {
      const t = part.trim().toLowerCase();
      if (!t || t === "auto") return null;
      const n = Number(t);
      return Number.isFinite(n) && n > 0 ? clampRange(n, min, max) : null;
    });
    return out.some((n) => n !== null) ? out : null;
  }

  // ```table border=none color=#8b5cf6 head=#eee fill=#fff width=600 cols=220,auto layout
  // 认不出的键直接忽略,写错一个词不该把整张表变成错误提示。
  function parseTableOptions(rest) {
    const out = {
      border: null, color: null, head: null, fill: null,
      width: null, cols: null, rows: null, layout: false,
    };
    for (const token of String(rest || "").trim().split(/\s+/)) {
      if (!token) continue;
      if (token.toLowerCase() === "layout") { out.layout = true; continue; }
      const at = token.indexOf("=");
      if (at < 0) continue;
      const key = token.slice(0, at).toLowerCase();
      const value = token.slice(at + 1);
      if (key === "border" && Object.prototype.hasOwnProperty.call(TABLE_BORDER_PX, value.toLowerCase())) {
        out.border = value.toLowerCase();
      } else if ((key === "color" || key === "colour") && COLOR_RE.test(value)) {
        out.color = value;
      } else if ((key === "head" || key === "header") && COLOR_RE.test(value)) {
        out.head = value;
      } else if ((key === "fill" || key === "bg" || key === "background") && COLOR_RE.test(value)) {
        out.fill = value;
      } else if (key === "width") {
        const n = Number(value);
        if (Number.isFinite(n) && n > 0) out.width = clampRange(n, 160, 2400);
      } else if (key === "cols" || key === "columns") {
        out.cols = parseSizeList(value, 40, 2400);
      } else if (key === "rows") {
        out.rows = parseSizeList(value, 24, 1200);
      }
    }
    return out;
  }

  // Obsidian 写法:![alt|300](url) / |300x200 / |x400。只读尺寸,不回写源文。
  function splitMediaSize(alt) {
    const m = /^(.*)\|(?:(\d+)(?:x(\d+))?|x(\d+))$/.exec(String(alt || ""));
    if (!m) return { alt: String(alt || ""), width: 0, height: 0 };
    return {
      alt: m[1],
      width: m[2] ? clampRange(Number(m[2]), 40, 2400) : 0,
      height: (m[3] || m[4]) ? clampRange(Number(m[3] || m[4]), 40, 2400) : 0,
    };
  }

  function mediaStyleAttr(width, height) {
    const bits = [];
    if (width) bits.push("width:" + width + "px", "max-width:none");
    if (height) bits.push("height:" + height + "px");
    return bits.length ? ' style="' + bits.join(";") + '"' : "";
  }

  function stripFenceIndent(line, n) {
    let i = 0;
    while (i < n && i < line.length && (line[i] === " " || line[i] === "\t")) i++;
    return line.slice(i);
  }

  function highlightCode(text, lang) {
    if (text.length > 200000) return escapeHTML(text);
    const hljs = root.hljs;
    if (!hljs || typeof hljs.highlight !== "function") return escapeHTML(text);
    const mapped = HL_ALIAS[lang] || lang;
    try {
      if (mapped && hljs.getLanguage && hljs.getLanguage(mapped)) {
        return hljs.highlight(text, { language: mapped, ignoreIllegals: true }).value;
      }
      if (!mapped && typeof hljs.highlightAuto === "function") return hljs.highlightAuto(text).value;
    } catch (e) { /* 退回纯文本 */ }
    return escapeHTML(text);
  }

  function renderCodeBlock(code, lang, ctx) {
    const shown = lang ? '<span class="md-code-lang">' + escapeHTML(lang) + "</span>" : "<span></span>";
    const body = highlightCode(code, lang);
    const cls = lang ? ' class="language-' + escapeHTML(HL_ALIAS[lang] || lang) + '"' : "";
    return '<div class="md-code-block"><div class="md-code-bar">' + shown + toolButton("copy-code", ctx.labels.copy, COPY_SVG) + '</div><pre class="md-code"><code' + cls + ">" + body + "</code></pre></div>";
  }

  function renderMermaid(code, width, ctx) {
    const style = width ? ' style="max-width:' + width + 'px"' : "";
    return '<div class="md-mermaid" data-pending="1"' + style + '><div class="md-mermaid-tools">' +
      toolButton("copy-mmd", ctx.labels.copy, COPY_SVG) +
      toolButton("zoom-mmd", ctx.labels.zoom, ZOOM_SVG) +
      toolButton("close-zoom", ctx.labels.close, CLOSE_SVG) +
      '</div><div class="md-mermaid-status">' + escapeHTML(ctx.labels.rendering) +
      '</div><pre class="md-mermaid-src">' + escapeHTML(code) +
      '</pre><div class="md-mermaid-error"><div class="md-mermaid-error-hd">' + escapeHTML(ctx.labels.diagramFailed) +
      '</div><pre class="md-mermaid-error-msg"></pre></div><div class="md-mermaid-canvas"></div></div>';
  }

  // sandbox 比 Launcher 更紧:不给 allow-same-origin,避免嵌入页拿到本应用的 cookie 与 DOM。
  const EMBED_SANDBOX = "allow-scripts allow-forms allow-modals allow-popups allow-downloads";

  function renderEmbed(spec) {
    const bits = [];
    if (spec.width) bits.push("width:" + spec.width + "px");
    bits.push("height:" + (spec.height || 380) + "px");
    const sized = spec.width ? " sized" : "";
    return '<div class="md-embed' + sized + '">' +
      '<div class="md-embed-bar"><span class="md-embed-url" title="' + escapeHTML(spec.display) + '">' +
      escapeHTML(spec.display) + "</span>" +
      '<a class="md-embed-open" href="' + escapeHTML(spec.href) + '" target="_blank" rel="noopener noreferrer" title="' +
      escapeHTML(spec.display) + '">↗</a></div>' +
      '<iframe class="md-embed-frame" src="' + escapeHTML(spec.href) + '" title="' + escapeHTML(spec.display) +
      '" sandbox="' + EMBED_SANDBOX + '" referrerpolicy="no-referrer" style="' + bits.join(";") + '"></iframe></div>';
  }

  function slugify(text) {
    const plain = String(text || "").replace(/[`*_~\[\]()]/g, "");
    const id = plain.toLowerCase().replace(/[^\p{L}\p{N}\s_-]/gu, "").trim().replace(/\s+/g, "-");
    return id || "section";
  }

  function headingId(ctx, raw) {
    let id = slugify(raw);
    const n = ctx.ids.get(id) || 0;
    ctx.ids.set(id, n + 1);
    if (n) id += "-" + (n + 1);
    return id;
  }

  function isAlignClose(line, tag) {
    return new RegExp("^\\s*<\\/" + tag + "\\s*>\\s*$", "i").test(line);
  }

  function isBlockStart(line, next) {
    return FENCE_RE.test(line) ||
      HR_RE.test(line) ||
      HEAD_RE.test(line) ||
      LIST_RE.test(line) ||
      QUOTE_RE.test(line) ||
      DETAILS_OPEN_RE.test(line) ||
      DETAILS_ONE_LINE_RE.test(line) ||
      ALIGN_OPEN_RE.test(line) ||
      (isTableRow(line) && next !== undefined && isTableSep(next));
  }

  function parseList(lines, start) {
    const first = LIST_RE.exec(lines[start]);
    if (!first) return null;
    const indent = first[1].length;
    const ordered = first[3] !== undefined;
    const items = [];
    let i = start;
    while (i < lines.length) {
      if (lines[i].trim() === "") {
        let j = i + 1;
        while (j < lines.length && lines[j].trim() === "") j++;
        const peek = j < lines.length ? LIST_RE.exec(lines[j]) : null;
        if (!peek || peek[1].length !== indent || (peek[3] !== undefined) !== ordered) break;
        i = j;
      }
      const m = LIST_RE.exec(lines[i]);
      if (!m || m[1].length !== indent || (m[3] !== undefined) !== ordered) break;
      let text = m[4];
      let task;
      const taskMatch = TASK_RE.exec(text);
      if (taskMatch) {
        task = taskMatch[1].toLowerCase() === "x";
        text = taskMatch[2];
      }
      const startNum = ordered ? Number(m[3]) : 0;
      i++;
      while (i < lines.length && lines[i].trim() !== "") {
        const deeper = LIST_RE.exec(lines[i]);
        if (deeper) break;
        if (FENCE_RE.test(lines[i]) || HEAD_RE.test(lines[i]) || QUOTE_RE.test(lines[i])) break;
        const lead = (lines[i].match(/^[ \t]*/) || [""])[0].length;
        if (lead <= indent) break;
        text += "\n" + lines[i].trim();
        i++;
      }
      let children = null;
      if (i < lines.length) {
        const deeper = LIST_RE.exec(lines[i]);
        if (deeper && deeper[1].length > indent) {
          const sub = parseList(lines, i);
          if (sub) { children = sub.list; i = sub.next; }
        }
      }
      items.push({ text: text, task: task, startNum: startNum, children: children });
    }
    return { list: { ordered: ordered, items: items }, next: i };
  }

  function renderList(node, ctx) {
    if (!node || !node.items.length) return "";
    const tag = node.ordered ? "ol" : "ul";
    const start = node.ordered && node.items[0].startNum > 1 ? ' start="' + node.items[0].startNum + '"' : "";
    const lis = node.items.map((it) => {
      const cls = it.task !== undefined ? ' class="md-task"' : "";
      const box = it.task !== undefined
        ? '<input type="checkbox" class="md-task-box" disabled' + (it.task ? " checked" : "") + ">"
        : "";
      const child = it.children ? renderList(it.children, ctx) : "";
      return "<li" + cls + ">" + box + renderInlineLines(it.text, ctx) + child + "</li>";
    }).join("");
    return "<" + tag + ' class="md-list"' + start + ">" + lis + "</" + tag + ">";
  }

  function renderTable(header, aligns, rows, ctx, table) {
    const opts = table || {};
    const cols = Array.isArray(opts.cols) ? opts.cols.slice(0, header.length) : null;
    const hasCols = cols && cols.some((n) => n);
    const colgroup = hasCols
      ? "<colgroup>" + cols.map((w) => (w ? '<col style="width:' + w + 'px">' : "<col>")).join("") + "</colgroup>"
      : "";
    const rowH = (i) => {
      const n = opts.rows && opts.rows[i];
      return n ? ' style="height:' + n + 'px"' : "";
    };
    const head = header.map((cell, n) => {
      const align = aligns[n] ? ' style="text-align:' + aligns[n] + '"' : "";
      return "<th" + align + ">" + renderCell(cell, ctx) + "</th>";
    }).join("");
    const body = rows.map((row, ri) => {
      const cells = header.map((_, n) => {
        const align = aligns[n] ? ' style="text-align:' + aligns[n] + '"' : "";
        return "<td" + align + ">" + renderCell(row[n] || "", ctx) + "</td>";
      }).join("");
      return "<tr" + rowH(ri + 1) + ">" + cells + "</tr>";
    }).join("");
    const layout = hasCols ? " md-table-fixed" : "";
    const width = opts.width ? ' style="width:' + opts.width + 'px;max-width:none"' : "";
    return '<div class="md-table-wrap"><table class="md-table' + layout + '"' + width + ">" + colgroup +
      "<thead><tr" + rowH(0) + ">" + head + "</tr></thead><tbody>" + body + "</tbody></table></div>";
  }

  function renderCallout(kind, title, body, ctx, depth) {
    const label = ctx.labels[kind] || kind;
    const shown = title ? renderInline(title, ctx, 0) : escapeHTML(label);
    const inner = body.some((l) => l.trim() !== "")
      ? '<div class="md-callout-body">' + renderBlocks(body, ctx, depth + 1) + "</div>"
      : "";
    return '<div class="md-callout md-callout-' + kind + '"><div class="md-callout-hd">' + (CALLOUT_SVG[kind] || "") + "<span>" + shown + "</span></div>" + inner + "</div>";
  }

  function renderBlocks(lines, ctx, depth, table) {
    if (depth > MAX_BLOCK_DEPTH) return '<pre class="md-code"><code>' + escapeHTML(lines.join("\n")) + "</code></pre>";
    const out = [];
    let i = 0;
    if (depth === 0 && /^---\s*$/.test(lines[0] || "")) {
      let close = -1;
      for (let n = 1; n < Math.min(lines.length, 80); n++) {
        if (/^(?:---|\.\.\.)\s*$/.test(lines[n])) { close = n; break; }
      }
      if (close > 1 && lines.slice(1, close).some((l) => l.includes(":"))) {
        out.push('<pre class="md-frontmatter">' + escapeHTML(lines.slice(1, close).join("\n")) + "</pre>");
        i = close + 1;
      }
    }
    while (i < lines.length) {
      const line = lines[i];
      const fence = line.match(FENCE_RE);
      if (fence) {
        const marker = fence[2];
        const ch = marker[0] === "~" ? "~" : "`";
        const closeRe = new RegExp("^[ \\t]*" + ch + "{" + marker.length + ",}[ \\t]*$");
        const indent = fence[1].length;
        const body = [];
        i++;
        while (i < lines.length && !closeRe.test(lines[i])) body.push(stripFenceIndent(lines[i++], indent));
        if (i < lines.length) i++;
        const code = body.join("\n");
        const info = fence[3] || "";
        const lang = fenceLang(info);
        const rest = fenceRest(info);
        if (lang === "mermaid") {
          out.push(renderMermaid(code, fenceWidth(rest), ctx));
          continue;
        }
        if (lang === "embed") {
          const spec = parseEmbed(rest, body, ctx);
          if (spec) { out.push(renderEmbed(spec)); continue; }
        }
        if (lang === "table") {
          const opts = parseTableOptions(rest);
          const vars = [];
          // layout 是排版网格,边框必须为 0,不能被同一行里的 border= 又打开。
          if (opts.layout) vars.push("--md-table-bw:0px");
          else if (opts.border) vars.push("--md-table-bw:" + TABLE_BORDER_PX[opts.border] + "px");
          if (opts.color) vars.push("--md-table-bc:" + opts.color);
          if (opts.head) vars.push("--md-table-head-bg:" + opts.head);
          if (opts.fill) vars.push("--md-table-fill-bg:" + opts.fill);
          if (opts.width) vars.push("--md-table-w:" + opts.width + "px");
          const style = vars.length ? ' style="' + vars.join(";") + '"' : "";
          const layout = opts.layout ? ' data-layout="1"' : "";
          const head = opts.head ? ' data-head="1"' : "";
          const fill = opts.fill ? ' data-fill="1"' : "";
          const inner = renderBlocks(body, ctx, depth + 1, opts);
          out.push('<div class="md-table-scope"' + style + layout + head + fill + ">" + inner + "</div>");
          continue;
        }
        out.push(renderCodeBlock(code, lang, ctx));
        continue;
      }

      if (HR_RE.test(line)) { out.push('<hr class="md-hr">'); i++; continue; }

      const head = line.match(HEAD_RE);
      if (head) {
        const level = head[1].length;
        const raw = head[2].replace(/\s+#*\s*$/, "");
        const id = headingId(ctx, raw);
        out.push("<h" + level + ' id="' + escapeHTML(id) + '">' + renderInline(raw, ctx, 0) + "</h" + level + ">");
        i++;
        continue;
      }

      const oneLine = DETAILS_ONE_LINE_RE.exec(line);
      const opened = oneLine || DETAILS_OPEN_RE.exec(line);
      if (opened) {
        const startOpen = opened[1] !== undefined;
        const summary = [];
        if (oneLine) summary.push(oneLine[2]);
        i++;
        if (!oneLine && i < lines.length) {
          const sm = SUMMARY_RE.exec(lines[i]);
          if (sm) { summary.push(sm[1]); i++; }
        }
        const body = [];
        while (i < lines.length && !DETAILS_CLOSE_RE.test(lines[i])) body.push(lines[i++]);
        if (i < lines.length) i++;
        const openAttr = startOpen ? " open" : "";
        out.push('<details class="md-details"' + openAttr + '><summary class="md-summary">' + renderInline(summary.join(" "), ctx, 0) + '</summary><div class="md-details-body">' + renderBlocks(body, ctx, depth + 1) + "</div></details>");
        continue;
      }

      const align = ALIGN_OPEN_RE.exec(line);
      if (align) {
        const tag = align[1].toLowerCase();
        const dir = align[2].toLowerCase();
        const body = [];
        i++;
        while (i < lines.length && !isAlignClose(lines[i], tag)) body.push(lines[i++]);
        if (i < lines.length) i++;
        out.push('<div class="md-align" style="text-align:' + dir + '">' + renderBlocks(body, ctx, depth + 1) + "</div>");
        continue;
      }

      if (LIST_RE.test(line)) {
        const parsed = parseList(lines, i);
        if (parsed) {
          out.push(renderList(parsed.list, ctx));
          i = parsed.next;
          continue;
        }
      }

      if (QUOTE_RE.test(line)) {
        const body = [];
        while (i < lines.length && QUOTE_RE.test(lines[i])) body.push(lines[i++].replace(QUOTE_RE, ""));
        const callout = CALLOUT_RE.exec((body[0] || "").trim());
        if (callout) {
          const kind = callout[1].toLowerCase();
          if (CALLOUT_KINDS.includes(kind)) {
            out.push(renderCallout(kind, callout[2].trim(), body.slice(1), ctx, depth));
            continue;
          }
        }
        out.push('<blockquote class="md-quote">' + renderBlocks(body, ctx, depth + 1) + "</blockquote>");
        continue;
      }

      if (line.trim() === "") { i++; continue; }

      if (isTableRow(line) && i + 1 < lines.length && isTableSep(lines[i + 1])) {
        const header = splitRow(line);
        const aligns = alignmentsOf(lines[i + 1]);
        i += 2;
        const rows = [];
        while (i < lines.length && isTableRow(lines[i]) && !isTableSep(lines[i])) rows.push(splitRow(lines[i++]));
        out.push(renderTable(header, aligns, rows, ctx, table));
        continue;
      }

      const para = [line];
      i++;
      while (i < lines.length && lines[i].trim() !== "" && !isBlockStart(lines[i], lines[i + 1])) para.push(lines[i++]);
      out.push("<p>" + renderInlineLines(para.join("\n"), ctx) + "</p>");
    }
    return out.join("\n");
  }

  function parseEmbed(info, body, ctx) {
    let url = "";
    let width = 0;
    let height = 0;
    for (const raw of [info].concat(body)) {
      const line = String(raw || "").trim();
      if (!line) continue;
      const h = /^height\s*:\s*(\d+)\s*$/i.exec(line);
      if (h) { height = clampRange(Number(h[1]), 120, 2000); continue; }
      const w = /^width\s*:\s*(\d+)\s*$/i.exec(line);
      if (w) { width = clampRange(Number(w[1]), 40, 2400); continue; }
      if (!url) url = line;
    }
    if (!url) return null;
    const href = safeHref(url, ctx.resolveURL);
    // 只放行 https 与本站文件。http 与 javascript: 退回代码块,让用户仍能看到自己写了什么。
    if (!href) return null;
    if (!/^https:\/\//i.test(href) && !href.startsWith("/api/raw/") && !href.startsWith("/api/file?")) return null;
    return { href: href, display: url, width: width, height: height };
  }

  function renderMarkdown(src, opts) {
    const ctx = {
      labels: labelsOf(opts),
      resolveURL: opts && opts.resolveURL,
      ids: new Map(),
    };
    const lines = String(src == null ? "" : src).replace(/\r\n?/g, "\n").split("\n");
    return renderBlocks(lines, ctx, 0);
  }

  root.sailMarkdown = { render: renderMarkdown };
})(typeof globalThis !== "undefined" ? globalThis : this);
