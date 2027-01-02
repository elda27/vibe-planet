/**
 * Normalizes LaTeX math delimiters in Markdown before passing to react-markdown + remark-math.
 *
 * - Preserves fenced code blocks (``` / ~~~) and inline code spans (`...`) verbatim.
 * - Converts `\[ ... \]` to display math (`$$\n...\n$$`, or single-line `$$...$$` inside table rows).
 * - Converts `\( ... \)` to inline math (`$...$`).
 * - Expands standalone single-line `$$ ... $$` into multi-line `$$\n...\n$$` so remark-math
 *   renders it in display mode (`.katex-display`).
 * - Applies Pandoc/GFM single-dollar rules so currency amounts (`$5 and $10`, `$10-$20`) and
 *   shell variables (`$HOME and $PATH`) are escaped as `\$` rather than misparsed as math.
 */

interface Segment {
  isCode: boolean;
  text: string;
}

function splitFencedCodeBlocks(input: string): Segment[] {
  const lines = input.split('\n');
  const segments: Segment[] = [];
  let buffer: string[] = [];
  let inFence = false;
  let fenceChar = '';
  let fenceLen = 0;

  const flush = (isCode: boolean) => {
    if (buffer.length === 0) return;
    segments.push({ isCode, text: buffer.join('\n') });
    buffer = [];
  };

  for (const line of lines) {
    if (!inFence) {
      const openMatch = line.match(/^[ \t]{0,3}(?:>[ \t]?)*[ \t]{0,3}(`{3,}|~{3,})(.*)$/);
      if (openMatch) {
        const marker = openMatch[1];
        const info = openMatch[2] || '';
        const ch = marker[0];
        // CommonMark: backtick fence info strings cannot contain backticks.
        if (ch !== '`' || !info.includes('`')) {
          flush(false);
          inFence = true;
          fenceChar = ch;
          fenceLen = marker.length;
          buffer.push(line);
          continue;
        }
      }
      buffer.push(line);
    } else {
      buffer.push(line);
      const closeRe = new RegExp(`^[ \\t]{0,3}(?:>[ \\t]?)*[ \\t]{0,3}${fenceChar}{${fenceLen},}[ \\t]*$`);
      if (closeRe.test(line)) {
        flush(true);
        inFence = false;
        fenceChar = '';
        fenceLen = 0;
      }
    }
  }

  flush(inFence);
  return segments;
}

function isWhitespace(ch: string | undefined): boolean {
  return ch !== undefined && /\s/.test(ch);
}

function isAsciiDigit(ch: string | undefined): boolean {
  return ch !== undefined && ch >= '0' && ch <= '9';
}

function getCurrentLineBefore(text: string, pos: number): string {
  const lastNl = text.lastIndexOf('\n', pos - 1);
  return lastNl === -1 ? text.slice(0, pos) : text.slice(lastNl + 1, pos);
}

function extractBlockquotePrefix(linePrefix: string): string {
  const match = linePrefix.match(/^([ \t]{0,3}(?:>[ \t]?)+)/);
  return match ? match[1] : '';
}

function computeBlockContinuationPrefix(lineBefore: string): string {
  const listMatch = lineBefore.match(/^([ \t]{0,3}(?:>[ \t]?)*)([ \t]*)((?:[-*+]|\d+[.)])[ \t]+)/);
  if (listMatch) {
    const [, bq, indent, marker] = listMatch;
    return `${bq}${indent}${' '.repeat(marker.length)}`;
  }
  return extractBlockquotePrefix(lineBefore);
}

function formatDisplayMathBlock(
  rawInner: string,
  linePrefix: string,
  bqPrefix: string,
  onlyPrefixBefore: boolean,
  hasTrailingText: boolean
): string {
  const rawLines = rawInner.split('\n');
  let start = 0;
  let end = rawLines.length - 1;
  while (start <= end && rawLines[start].trim() === '') start++;
  while (end >= start && rawLines[end].trim() === '') end--;

  const indentPart = linePrefix.slice(bqPrefix.length);
  const formattedLines = rawLines.slice(start, end + 1).map((line) => {
    let stripped = line;
    if (bqPrefix && stripped.startsWith(bqPrefix)) {
      stripped = stripped.slice(bqPrefix.length);
    } else if (bqPrefix) {
      stripped = stripped.replace(/^[ \t]{0,3}(?:>[ \t]?)+/, '');
    }
    if (indentPart && stripped.startsWith(indentPart)) {
      stripped = stripped.slice(indentPart.length);
    } else if (indentPart && stripped.trim() === '') {
      stripped = '';
    }
    if (start === end) {
      stripped = stripped.trim();
    }
    return stripped === '' ? bqPrefix.trimEnd() : `${linePrefix}${stripped}`;
  });

  const lead = onlyPrefixBefore ? '' : `\n${linePrefix}`;
  const trail = hasTrailingText ? `\n${linePrefix}` : '';
  return `${lead}$$\n${formattedLines.join('\n')}\n${linePrefix}$$${trail}`;
}

function isTableRowPrefix(linePrefix: string): boolean {
  return linePrefix.trimStart().startsWith('|');
}

function findUnescapedDelimiter(text: string, start: number, delim: string, stopAtBlankLine: boolean): number {
  const len = text.length;
  for (let i = start; i < len; i++) {
    const ch = text[i];
    if (stopAtBlankLine && ch === '\n' && text[i + 1] === '\n') {
      return -1;
    }
    if (ch === '\\') {
      if (delim.startsWith('\\') && text.startsWith(delim, i)) {
        return i;
      }
      // Skip escaped character (e.g. \\ or \$ or \])
      i++;
      continue;
    }
    if (!delim.startsWith('\\') && text.startsWith(delim, i)) {
      return i;
    }
  }
  return -1;
}

function transformTextSegment(text: string): string {
  const len = text.length;
  let out = '';
  let i = 0;

  while (i < len) {
    const ch = text[i];

    // 1. Inline code span (`...`)
    if (ch === '`') {
      let tickLen = 1;
      while (i + tickLen < len && text[i + tickLen] === '`') {
        tickLen++;
      }
      const closingSearchStart = i + tickLen;
      let closeIdx = -1;
      let j = closingSearchStart;
      while (j < len) {
        if (text[j] === '`') {
          let runLen = 1;
          while (j + runLen < len && text[j + runLen] === '`') {
            runLen++;
          }
          if (runLen === tickLen) {
            closeIdx = j;
            break;
          }
          j += runLen;
        } else {
          j++;
        }
      }
      if (closeIdx !== -1) {
        out += text.slice(i, closeIdx + tickLen);
        i = closeIdx + tickLen;
      } else {
        out += text.slice(i, i + tickLen);
        i += tickLen;
      }
      continue;
    }

    // 2. Backslash sequences: \\, \$, \[...\], \(...\), or other escaped char
    if (ch === '\\' && i + 1 < len) {
      const next = text[i + 1];

      if (next === '\\' || next === '$') {
        out += text.slice(i, i + 2);
        i += 2;
        continue;
      }

      // Display math: \[ ... \]
      if (next === '[') {
        const closeIdx = findUnescapedDelimiter(text, i + 2, '\\]', false);
        if (closeIdx !== -1) {
          const rawInner = text.slice(i + 2, closeIdx);
          const inner = rawInner.trim();
          if (inner.length > 0) {
            const lineBefore = getCurrentLineBefore(text, i);
            if (isTableRowPrefix(lineBefore)) {
              out += `$$${inner.replace(/\s*\n\s*/g, ' ')}$$`;
            } else {
              const bqPrefix = extractBlockquotePrefix(lineBefore);
              const onlyPrefixBefore = lineBefore.slice(bqPrefix.length).trim() === '';
              const linePrefix = onlyPrefixBefore ? lineBefore : computeBlockContinuationPrefix(lineBefore);
              const nextNl = text.indexOf('\n', closeIdx + 2);
              const restOfLine = nextNl === -1 ? text.slice(closeIdx + 2) : text.slice(closeIdx + 2, nextNl);
              const hasTrailingText = restOfLine.trim().length > 0;
              out += formatDisplayMathBlock(rawInner, linePrefix, bqPrefix, onlyPrefixBefore, hasTrailingText);
            }
            i = closeIdx + 2;
            continue;
          }
        }
        out += '\\[';
        i += 2;
        continue;
      }

      // Inline math: \( ... \)
      if (next === '(') {
        const closeIdx = findUnescapedDelimiter(text, i + 2, '\\)', true);
        if (closeIdx !== -1) {
          const inner = text.slice(i + 2, closeIdx).trim();
          if (inner.length > 0) {
            out += `$${inner}$`;
            i = closeIdx + 2;
            continue;
          }
        }
        out += '\\(';
        i += 2;
        continue;
      }

      // Preserve any other backslash escape (e.g. \`) so it doesn't open code/math
      out += text.slice(i, i + 2);
      i += 2;
      continue;
    }

    // 3. Double-dollar math: $$ ... $$
    if (ch === '$' && text[i + 1] === '$') {
      const closeIdx = findUnescapedDelimiter(text, i + 2, '$$', false);
      if (closeIdx !== -1) {
        const inner = text.slice(i + 2, closeIdx);
        const lineBefore = getCurrentLineBefore(text, i);
        const bqPrefix = extractBlockquotePrefix(lineBefore);
        const onlyPrefixBefore = lineBefore.slice(bqPrefix.length).trim() === '';
        const nextNl = text.indexOf('\n', closeIdx + 2);
        const restOfLine = nextNl === -1 ? text.slice(closeIdx + 2) : text.slice(closeIdx + 2, nextNl);
        const standaloneBlock =
          !isTableRowPrefix(lineBefore) &&
          onlyPrefixBefore &&
          restOfLine.trim() === '' &&
          inner.trim().length > 0;

        if (standaloneBlock) {
          // Preserve full leading indentation (e.g. inside bullet/numbered/nested lists)
          // across opening $$, inner lines, and closing $$ so CommonMark list parsing
          // never splits the block and inverts subsequent $$ delimiters.
          out += formatDisplayMathBlock(inner, lineBefore, bqPrefix, true, false);
        } else {
          out += text.slice(i, closeIdx + 2);
        }
        i = closeIdx + 2;
        continue;
      }
      out += '$$';
      i += 2;
      continue;
    }

    // 4. Single-dollar inline math: $ ... $
    if (ch === '$') {
      const nextChar = text[i + 1];
      if (nextChar === undefined || isWhitespace(nextChar)) {
        out += '\\$';
        i++;
        continue;
      }

      // Find the very first unescaped '$' in the same paragraph.
      let closeIdx = -1;
      for (let j = i + 1; j < len; j++) {
        if (text[j] === '\n' && text[j + 1] === '\n') {
          break;
        }
        if (text[j] === '\\' && j + 1 < len) {
          j++;
          continue;
        }
        if (text[j] === '$') {
          closeIdx = j;
          break;
        }
      }

      if (
        closeIdx > i + 1 &&
        text[closeIdx + 1] !== '$' &&
        !isWhitespace(text[closeIdx - 1]) &&
        !isAsciiDigit(text[closeIdx + 1])
      ) {
        out += text.slice(i, closeIdx + 1);
        i = closeIdx + 1;
      } else {
        out += '\\$';
        i++;
      }
      continue;
    }

    out += ch;
    i++;
  }

  return out;
}

export function preprocessLatexMarkdown(markdown: string): string {
  if (!markdown || (!markdown.includes('$') && !markdown.includes('\\(') && !markdown.includes('\\['))) {
    return markdown;
  }

  const normalized = markdown.replace(/\r\n/g, '\n');
  const segments = splitFencedCodeBlocks(normalized);
  return segments
    .map((seg) => (seg.isCode ? seg.text : transformTextSegment(seg.text)))
    .join('\n');
}
