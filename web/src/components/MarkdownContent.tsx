import { memo, useMemo, useState, isValidElement, type ReactNode } from 'react';
import ReactMarkdown, { type Components } from 'react-markdown';
import remarkGfm from 'remark-gfm';
import remarkMath from 'remark-math';
import rehypeKatex from 'rehype-katex';
import rehypeHighlight from 'rehype-highlight';
import { Check, Copy } from 'lucide-react';
import { preprocessLatexMarkdown } from '../utils/latexMarkdown';

interface MarkdownContentProps {
  content: string;
  className?: string;
}

const REMARK_PLUGINS: any[] = [remarkGfm, remarkMath];
const REHYPE_PLUGINS: any[] = [
  [
    rehypeKatex,
    {
      strict: 'ignore',
      trust: false,
      errorColor: '#f87171',
      maxSize: 100,
      maxExpand: 1000,
    },
  ],
  [
    rehypeHighlight,
    {
      detect: false,
      aliases: {
        typescript: ['tsx'],
        javascript: ['jsx'],
        bash: ['sh', 'zsh', 'shell'],
      },
    },
  ],
];

function extractText(node: ReactNode): string {
  if (typeof node === 'string' || typeof node === 'number') {
    return String(node);
  }
  if (Array.isArray(node)) {
    return node.map(extractText).join('');
  }
  if (isValidElement<{ children?: ReactNode }>(node)) {
    return extractText(node.props.children);
  }
  return '';
}

function extractLanguage(node: ReactNode): string {
  if (isValidElement<{ className?: string }>(node)) {
    const className = node.props.className || '';
    const match = className.match(/language-([\w-+#.]+)/);
    if (match) return match[1];
  }
  return '';
}

function CodeBlock({ children }: { children?: ReactNode }) {
  const [copied, setCopied] = useState(false);
  const lang = extractLanguage(children);
  const rawText = extractText(children).replace(/\n$/, '');

  const handleCopy = () => {
    if (!rawText) return;
    navigator.clipboard?.writeText(rawText).then(() => {
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    });
  };

  return (
    <div className="md-code-block my-2.5 rounded-xl border border-slate-800 bg-slate-950/90 overflow-hidden">
      <div className="flex items-center justify-between gap-2 px-3 py-1.5 bg-slate-900/90 border-b border-slate-800/90 text-[11px] text-slate-400">
        <span className="font-mono lowercase truncate">{lang || 'code'}</span>
        <button
          type="button"
          onClick={handleCopy}
          className="inline-flex items-center gap-1 text-[11px] text-slate-400 hover:text-slate-100 transition shrink-0"
          title="コードをコピー"
        >
          {copied ? (
            <>
              <Check className="w-3 h-3 text-emerald-400" />
              <span className="text-emerald-300">Copied</span>
            </>
          ) : (
            <>
              <Copy className="w-3 h-3" />
              <span>Copy</span>
            </>
          )}
        </button>
      </div>
      <pre className="p-3 overflow-x-auto text-[12.5px] leading-relaxed font-mono text-slate-200 m-0">
        {children}
      </pre>
    </div>
  );
}

const MARKDOWN_COMPONENTS: Components = {
  pre({ children }) {
    return <CodeBlock>{children}</CodeBlock>;
  },
  code({ className, children, ...props }) {
    return (
      <code className={className} {...props}>
        {children}
      </code>
    );
  },
  a({ href, children, ...props }) {
    const isExternal = Boolean(href && /^(https?:|mailto:)/i.test(href));
    return (
      <a
        href={href}
        target={isExternal ? '_blank' : undefined}
        rel={isExternal ? 'noopener noreferrer' : undefined}
        className="text-indigo-400 hover:text-indigo-300 underline underline-offset-2 decoration-indigo-400/50 hover:decoration-indigo-300 break-words transition"
        {...props}
      >
        {children}
      </a>
    );
  },
  table({ children, ...props }) {
    return (
      <div className="my-2.5 overflow-x-auto rounded-lg border border-slate-800">
        <table className="w-full border-collapse text-left text-[12.5px]" {...props}>
          {children}
        </table>
      </div>
    );
  },
  thead({ children, ...props }) {
    return (
      <thead className="bg-slate-800/70 text-slate-200 border-b border-slate-800" {...props}>
        {children}
      </thead>
    );
  },
  tr({ children, ...props }) {
    return (
      <tr className="border-t border-slate-800/80 first:border-t-0 hover:bg-slate-800/30 transition" {...props}>
        {children}
      </tr>
    );
  },
  th({ children, ...props }) {
    return (
      <th className="px-3 py-1.5 font-semibold text-slate-200 whitespace-nowrap" {...props}>
        {children}
      </th>
    );
  },
  td({ children, ...props }) {
    return (
      <td className="px-3 py-1.5 text-slate-300 align-top" {...props}>
        {children}
      </td>
    );
  },
  blockquote({ children, ...props }) {
    return (
      <blockquote
        className="my-2.5 border-l-2 border-indigo-500/60 bg-slate-950/40 pl-3.5 pr-3 py-1.5 rounded-r-lg text-slate-300 [&>p]:my-1 [&>p:first-child]:mt-0 [&>p:last-child]:mb-0"
        {...props}
      >
        {children}
      </blockquote>
    );
  },
  hr(props) {
    return <hr className="my-3.5 border-slate-800" {...props} />;
  },
  img({ src, alt, ...props }) {
    return (
      <img
        src={src}
        alt={alt || ''}
        loading="lazy"
        className="max-w-full rounded-lg border border-slate-800 my-2"
        {...props}
      />
    );
  },
  input({ type, checked, ...props }) {
    if (type === 'checkbox') {
      return (
        <input
          type="checkbox"
          checked={Boolean(checked)}
          readOnly
          disabled
          className="mr-1.5 align-middle accent-indigo-500 rounded border-slate-600 bg-slate-900"
          {...props}
        />
      );
    }
    return <input type={type} checked={checked} {...props} />;
  },
};

export const MarkdownContent = memo(function MarkdownContent({ content, className = '' }: MarkdownContentProps) {
  const normalizedContent = useMemo(() => preprocessLatexMarkdown(content), [content]);

  return (
    <div className={`markdown-body min-w-0 break-words leading-relaxed text-[13.5px] text-slate-100 ${className}`}>
      <ReactMarkdown
        remarkPlugins={REMARK_PLUGINS}
        rehypePlugins={REHYPE_PLUGINS}
        components={MARKDOWN_COMPONENTS}
      >
        {normalizedContent}
      </ReactMarkdown>
    </div>
  );
});
