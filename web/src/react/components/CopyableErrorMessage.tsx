import { useEffect, useRef, useState } from 'react';

interface CopyableErrorMessageProps {
  message: string;
}

export function CopyableErrorMessage({ message }: CopyableErrorMessageProps) {
  const [copied, setCopied] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => () => {
    if (timer.current) clearTimeout(timer.current);
  }, []);

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(message);
      setCopied(true);
      if (timer.current) clearTimeout(timer.current);
      timer.current = setTimeout(() => setCopied(false), 1500);
    } catch {
      // Preserve the selectable text when clipboard permission is unavailable.
    }
  };

  return (
    <>
      <span className="min-w-0 flex-1 select-text whitespace-pre-wrap break-words">
        {message}
      </span>
      <button
        type="button"
        className="flex-shrink-0 text-xs font-semibold underline underline-offset-2 hover:opacity-80"
        onClick={() => void copy()}
        aria-label="Copy error message"
        title="Copy error message"
      >
        {copied ? 'Copied' : 'Copy'}
      </button>
    </>
  );
}
