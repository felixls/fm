#!/usr/bin/env python3
"""Convert captured terminal text to styled HTML for screenshots.

Reads the output of `tmux capture-pane -e -p` (a grid of lines carrying ANSI
escapes) and writes an HTML page rendering the same grid in a monospace pre,
so a browser screenshot shows the TUI with its colors.
"""
import html
import os
import re
import sys

BASIC = {
    30: "#000000", 31: "#FF5555", 32: "#50FA7B", 33: "#F1FA8C",
    34: "#BD93F9", 35: "#FF79C6", 36: "#8BE9FD", 37: "#ABB7B7",
    90: "#6272A4", 91: "#FF6E6E", 92: "#69FF94", 93: "#FFFFA5",
    94: "#D6ACFF", 95: "#FF92DF", 96: "#A4FFFF", 97: "#FFFFFF",
}

TOKEN = re.compile(
    r"\x1b\[[0-9;]*m"          # SGR
    r"|\x1b\[[0-9;?]*[@-~]"    # other CSI
    r"|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)"  # OSC
    r"|.",
    re.S,
)

# Emoji are double-width cells in the terminal but their fallback glyphs are
# not sized to a monospace cell: pin them (and the misc symbols / arrows) to
# whole ch widths so the columns of every row stay aligned in any font.
WIDE = re.compile(r"[\U0001F300-\U0001FAFF]")
NARROW = re.compile(r"[\u2190-\u21FF\u2300-\u23FF\u2600-\u26FF\u2700-\u27BF]")


def pin_glyphs(line):
    """Wrap width-sensitive glyphs in fixed-width spans (cell = 1ch)."""
    return NARROW.sub(r'<span class="w1">\g<0></span>',
                      WIDE.sub(r'<span class="w2">\g<0></span>', line))


def apply_sgr(style, params):
    """Return the new (fg, bg, bold) style after applying SGR params."""
    fg, bg, bold = style
    ps = params.split(";") if params else []
    if not ps or ps == [""]:
        ps = ["0"]
    i = 0
    while i < len(ps):
        if ps[i] == "":
            i += 1
            continue
        n = int(ps[i])
        if n == 0:
            fg, bg, bold = None, None, False
        elif n == 1:
            bold = True
        elif n == 22:
            bold = False
        elif 30 <= n <= 37 or 90 <= n <= 97:
            fg = BASIC[n]
        elif n == 39:
            fg = None
        elif 40 <= n <= 47:
            bg = BASIC[n]
        elif 100 <= n <= 107:
            bg = BASIC[n - 10]
        elif n == 49:
            bg = None
        elif n in (38, 48) and i + 4 < len(ps) and ps[i + 1] == "2":
            color = "#%02x%02x%02x" % (int(ps[i + 2]), int(ps[i + 3]), int(ps[i + 4]))
            if n == 38:
                fg = color
            else:
                bg = color
            i += 4
        i += 1
    return fg, bg, bold


def style_attr(style):
    fg, bg, bold = style
    parts = []
    if fg:
        parts.append("color:" + fg)
    if bg:
        parts.append("background:" + bg)
    if bold:
        parts.append("font-weight:bold")
    return ";".join(parts)


def render_line(line):
    parts = []
    text = []
    style = (None, None, False)

    def flush():
        if not text:
            return
        chunk = html.escape("".join(text))
        text.clear()
        attr = style_attr(style)
        parts.append('<span style="%s">%s</span>' % (attr, chunk) if attr else chunk)

    for m in TOKEN.finditer(line):
        tok = m.group(0)
        if tok.startswith("\x1b[") and tok.endswith("m"):
            flush()
            style = apply_sgr(style, tok[2:-1])
        elif tok.startswith("\x1b"):
            continue  # drop cursor moves and friends
        else:
            text.append(tok)
    flush()
    return "".join(parts)


def main():
    src, dst = sys.argv[1], sys.argv[2]
    scale = float(os.environ.get("FM_SHOT_SCALE", "1")) or 1
    px = int(13 * scale)
    with open(src, encoding="utf-8") as fh:
        lines = [pin_glyphs(render_line(line)) for line in fh.read().split("\n")]
    page = (
        "<!doctype html><meta charset=\"utf-8\"><title>fm</title>\n"
        "<style>\n"
        "body { background:#15151f; margin:0; padding:%dpx; }\n"
        "pre { font:%dpx/1.25 'Fira Code', ui-monospace, monospace; "
        "font-variant-ligatures:none; color:#ABB7B7; margin:0; }\n"
        "pre .w1 { display:inline-block; width:1ch; text-align:center; }\n"
        "pre .w2 { display:inline-block; width:2ch; text-align:center; }\n"
        "</style>\n<pre>" % (10 * scale, px) + "\n".join(lines) + "</pre>\n"
    )
    with open(dst, "w", encoding="utf-8") as fh:
        fh.write(page)


if __name__ == "__main__":
    main()