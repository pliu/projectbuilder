import { useEffect, useRef, useState, useSyncExternalStore, type CSSProperties } from "react";

const darkMode = "(prefers-color-scheme: dark)";

function useDark(): boolean {
  return useSyncExternalStore(
    (changed) => {
      const query = matchMedia(darkMode);
      query.addEventListener("change", changed);
      return () => query.removeEventListener("change", changed);
    },
    () => matchMedia(darkMode).matches,
  );
}

// Mermaid has one configuration, so only one diagram is drawn at a time.
let queue: Promise<unknown> = Promise.resolve();
let drawn = 0;

function draw(source: string, dark: boolean): Promise<string> {
  const result = queue.then(async () => {
    const id = `diagram${++drawn}`; // a new one, because Mermaid removes what has it
    const { default: mermaid } = await import("mermaid");
    mermaid.initialize({
      startOnLoad: false,
      securityLevel: "strict",
      suppressErrorRendering: true,
      theme: dark ? "dark" : "neutral",
      // Diagrams can't set these, nor what Mermaid protects by itself.
      secure: ["theme", "themeVariables", "themeCSS", "darkMode"],
    });
    try {
      return naturalSize((await mermaid.render(id, source)).svg);
    } finally {
      document.getElementById(`d${id}`)?.remove(); // left behind after an error
    }
  });
  queue = result.catch(() => {});
  return result;
}

/** Gives the drawing the size its text was made for, instead of that of its place. */
function naturalSize(svg: string): string {
  const template = document.createElement("template");
  template.innerHTML = svg;
  const element = template.content.querySelector("svg");
  const size = element?.getAttribute("viewBox")?.split(/[\s,]+/);
  if (!element || size?.length !== 4) return svg;
  element.style.maxWidth = "";
  element.setAttribute("width", size[2]!);
  element.setAttribute("height", size[3]!);
  element.style.setProperty("--width", `${size[2]}px`); // for the zoom
  return template.innerHTML;
}

/**
 * Whether a part of Mermaid could not be loaded, in the words of Chrome, Firefox or Safari. A
 * page that was opened before an update asks for files that the server no longer has.
 */
const notLoaded = (error: string) => /dynamically imported module|Importing a module script failed/.test(error);

interface Props {
  source: string;
  /** Offers to comment on a diagram that can't be drawn. */
  onCommentError?: ((message: string) => void) | undefined;
}

export function Diagram({ source, onCommentError }: Props) {
  const dark = useDark();
  const [drawing, setDrawing] = useState<{ source: string; svg?: string; error?: string }>({ source });
  const [showSource, setShowSource] = useState(false);

  useEffect(() => {
    let current = true;
    draw(source, dark).then(
      (svg) => current && setDrawing({ source, svg }),
      (error: unknown) => current && setDrawing({ source, error: error instanceof Error ? error.message : String(error) }),
    );
    return () => {
      current = false;
    };
  }, [source, dark]);

  const { svg, error } = drawing.source === source ? drawing : {};
  if (error !== undefined) {
    return (
      <figure className="diagram">
        {notLoaded(error) ? (
          <Outdated />
        ) : (
          <div className="notice notice-error">
            This diagram can't be drawn. <pre>{error}</pre>
            {onCommentError && (
              <button
                type="button"
                className="button"
                onClick={() => onCommentError(`The diagram that starts with "${source.trim().split("\n")[0]}" can't be drawn:\n${error}`)}
              >
                Comment on this
              </button>
            )}
          </div>
        )}
        <Source text={source} />
      </figure>
    );
  }
  return (
    <figure className="diagram">
      {showSource ? (
        <Source text={source} />
      ) : svg === undefined ? (
        <p className="quiet">Drawing…</p>
      ) : (
        // Scrollable areas must be reachable by keyboard.
        <div className="diagram-area" tabIndex={0} role="img" aria-label="Diagram" dangerouslySetInnerHTML={{ __html: svg }} />
      )}
      <div className="buttons">
        <button type="button" className="link" onClick={() => setShowSource(!showSource)}>
          {showSource ? "Show the diagram" : "Show the source"}
        </button>
        {svg !== undefined && <FullScreen svg={svg} />}
      </div>
    </figure>
  );
}

function Outdated() {
  return (
    <div className="notice notice-error">
      <p>ProjectBuilder can't load its diagram library. It may have been updated. Reload the page.</p>
      <button type="button" className="button" onClick={() => location.reload()}>
        Reload
      </button>
    </div>
  );
}

function Source({ text }: { text: string }) {
  return (
    <pre tabIndex={0}>
      <code>{text}</code>
    </pre>
  );
}

const steps = [0.25, 0.5, 0.75, 1, 1.5, 2, 3, 4];

function FullScreen({ svg }: { svg: string }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [open, setOpen] = useState(false);
  const [step, setStep] = useState(steps.indexOf(1));

  useEffect(() => {
    if (open) dialog.current?.showModal();
  }, [open]);

  return (
    <>
      <button type="button" className="link" onClick={() => setOpen(true)}>
        Full screen
      </button>
      {open && (
        <dialog className="full-screen" ref={dialog} aria-label="Diagram" onClose={() => setOpen(false)}>
          <div className="buttons">
            <button type="button" className="button" disabled={step === 0} onClick={() => setStep(step - 1)}>
              Zoom out
            </button>
            <button type="button" className="button" disabled={step === steps.length - 1} onClick={() => setStep(step + 1)}>
              Zoom in
            </button>
            <span role="status">{steps[step]! * 100}%</span>
            <button type="button" className="button" onClick={() => dialog.current?.close()}>
              Close
            </button>
          </div>
          <div className="diagram-area" tabIndex={0} role="img" aria-label="Diagram">
            <div style={{ "--zoom": steps[step] } as CSSProperties} dangerouslySetInnerHTML={{ __html: svg }} />
          </div>
        </dialog>
      )}
    </>
  );
}
