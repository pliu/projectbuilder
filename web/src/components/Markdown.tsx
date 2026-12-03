import { createContext, isValidElement, memo, useContext, useEffect, useId, type ComponentProps, type ReactNode } from "react";
import ReactMarkdown, { type Components, type ExtraProps } from "react-markdown";
import { Link, useLocation } from "react-router";
import rehypeHighlight from "rehype-highlight";
import rehypeSlug from "rehype-slug";
import remarkGfm from "remark-gfm";
import { Diagram } from "./Diagram";

// Keep the ids within a text apart from each other, and from the rest of the page.
const headings = (id: string) => `${id}-h-`;
const footnotes = (id: string) => `${id}-n-`;

interface Props {
  text: string;
  /** Starts the ids within the text. Only needed for links from elsewhere. */
  id?: string;
  /** Returns the address within the app for a link to another document, which is shown
   * with the same id. */
  resolve?: ((href: string) => string | undefined) | undefined;
  onDiagramError?: ((message: string) => void) | undefined;
}

// Reaches links and diagrams without rendering the text again when it changes.
const Context = createContext<Omit<Props, "text"> & { id: string }>({ id: "" });

/**
 * Renders Markdown that an agent wrote, which is not trusted: there is no HTML and
 * no image, and links can't run scripts.
 */
export function Markdown({ text, id, resolve, onDiagramError }: Props) {
  const own = useId().replace(/\W/g, "");
  return (
    <Context value={{ id: id ?? own, resolve, onDiagramError }}>
      <Text text={text} id={id ?? own} />
    </Context>
  );
}

const Text = memo(function Text({ text, id }: { text: string; id: string }) {
  const { hash } = useLocation();
  useEffect(() => {
    // The browser looks for the heading before the text is there.
    if (hash.startsWith(`#${headings(id)}`)) document.getElementById(decode(hash.slice(1)))?.scrollIntoView();
  }, [hash, text, id]);
  return (
    <div className="markdown">
      <ReactMarkdown
        remarkPlugins={[remarkGfm]}
        remarkRehypeOptions={{ clobberPrefix: footnotes(id) }}
        rehypePlugins={[
          [rehypeSlug, { prefix: headings(id) }],
          [rehypeHighlight, { plainText: ["mermaid"] }],
        ]}
        components={components}
      >
        {text}
      </ReactMarkdown>
    </div>
  );
});

function decode(text: string): string {
  try {
    return decodeURIComponent(text);
  } catch {
    return text;
  }
}

const components: Components = {
  a: DocumentLink,
  img: ({ alt, src }) => (
    <span className="quiet">
      [Image not shown: {alt || "no description"}
      {src && `, ${src}`}]
    </span>
  ),
  pre: CodeBlock,
  table: ({ children }) => (
    <div className="table" tabIndex={0} role="group" aria-label="Table">
      <table>{children}</table>
    </div>
  ),
};

function DocumentLink({ node, href = "", children, ...props }: ComponentProps<"a"> & ExtraProps) {
  const { id, resolve } = useContext(Context);
  if (node?.properties["dataFootnoteRef"] !== undefined || node?.properties["dataFootnoteBackref"] !== undefined) {
    return (
      <a {...props} href={href}>
        {children}
      </a>
    ); // has the prefix
  }
  if (href.startsWith("#")) return <a href={`#${headings(id)}${href.slice(1)}`}>{children}</a>;
  const internal = resolve?.(href);
  const heading = href.split("#")[1];
  if (internal) return <Link to={internal + (heading ? `#${headings(id)}${heading}` : "")}>{children}</Link>;
  return (
    <a href={href} target="_blank" rel="noreferrer">
      {children}
    </a>
  );
}

function CodeBlock({ children }: { children?: ReactNode }) {
  const { onDiagramError } = useContext(Context);
  const source = diagramSource(children);
  if (source !== undefined) return <Diagram source={source} onCommentError={onDiagramError} />;
  return <pre tabIndex={0}>{children}</pre>;
}

function diagramSource(code: ReactNode): string | undefined {
  if (!isValidElement<{ className?: string; children?: ReactNode }>(code)) return undefined;
  const { className, children } = code.props;
  return className?.split(" ").includes("language-mermaid") ? String(children ?? "") : undefined;
}
