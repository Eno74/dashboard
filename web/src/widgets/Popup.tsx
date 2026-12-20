import { type ReactNode, useCallback, useId, useLayoutEffect, useRef, useState } from 'react';

/**
 * A modal <dialog> shown while mounted, on the shared popup surface (styles/layout.css '.modal'):
 * the browser keeps focus inside it, closes it on Escape and, closed before it leaves the page,
 * returns focus to where it was. A press on the backdrop closes it too. showModal() focuses the
 * first control; a control marked data-autofocus takes the focus instead.
 */
export function Modal({ className, label, role, describedBy, onClose, children }: {
  className: string;
  label: string;
  /** 'alertdialog' for a question that needs an answer. */
  role?: 'alertdialog';
  describedBy?: string;
  onClose: () => void;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useLayoutEffect(() => {
    const dialog = ref.current;
    dialog?.showModal();
    dialog?.querySelector<HTMLElement>('[data-autofocus]')?.focus();
    return () => dialog?.close();
  }, []);
  return (
    // biome-ignore lint/a11y/useKeyWithClickEvents: the backdrop press mirrors Escape, which the dialog handles itself
    <dialog
      ref={ref}
      className={`modal ${className}`}
      role={role}
      aria-label={label}
      aria-describedby={describedBy}
      // The close event is queued: one from a close() the cleanup made before showing it again
      // (StrictMode's second mount) arrives while the dialog is open again.
      onClose={(event) => { if (!event.currentTarget.open) onClose(); }}
      // The dialog has no padding: a press on itself is a press on the backdrop around the panel.
      onClick={(event) => { if (event.target === event.currentTarget) onClose(); }}
    >
      {children}
    </dialog>
  );
}

/** Head row of a popup: the card title with its accent dot, and a close button at the end. */
export function PopupHead({ title, titleId, level = 'h2', onClose, autoFocusClose = false }: {
  title: string;
  titleId?: string;
  level?: 'h2' | 'h3';
  onClose: () => void;
  autoFocusClose?: boolean;
}) {
  const Heading = level;
  return (
    <div className="card-head">
      <Heading id={titleId} className="card-title">{title}</Heading>
      <div className="card-actions">
        {/* biome-ignore lint/a11y/noAutofocus: set only where the close button is the dialog's first control */}
        <button type="button" className="icon-button popup-close" aria-label="닫기" title="닫기" autoFocus={autoFocusClose} onClick={onClose}>
          <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true">
            <path d="M6 6l12 12M18 6L6 18" />
          </svg>
        </button>
      </div>
    </div>
  );
}

export interface ConfirmOptions {
  /** Short heading, e.g. '페이지 삭제'. */
  title: string;
  message: string;
  confirmLabel: string;
  /** The action deletes or cannot be undone: the confirm button is drawn as a danger pill. */
  danger?: boolean;
}

interface ConfirmRequest extends ConfirmOptions {
  resolve: (confirmed: boolean) => void;
}

/**
 * A yes/no question on the popup surface in place of window.confirm. Render the returned element;
 * `confirm` shows it and resolves true for the confirm button, false for cancel, Escape or the backdrop.
 * The confirm button has the focus, so Enter confirms as it did with window.confirm.
 */
export function useConfirm(): [(options: ConfirmOptions) => Promise<boolean>, ReactNode] {
  const [request, setRequest] = useState<ConfirmRequest | null>(null);
  const confirm = useCallback((options: ConfirmOptions) => {
    const { promise, resolve } = Promise.withResolvers<boolean>();
    setRequest({ ...options, resolve });
    return promise;
  }, []);
  const element = request === null ? null : (
    <ConfirmDialog
      request={request}
      onSettle={(confirmed) => {
        request.resolve(confirmed);
        setRequest(null);
      }}
    />
  );
  return [confirm, element];
}

function ConfirmDialog({ request, onSettle }: { request: ConfirmRequest; onSettle: (confirmed: boolean) => void }) {
  const titleId = useId();
  const messageId = useId();
  return (
    <Modal className="confirm-dialog" label={request.title} role="alertdialog" describedBy={messageId} onClose={() => onSettle(false)}>
      <div className="popup">
        <PopupHead title={request.title} titleId={titleId} onClose={() => onSettle(false)} />
        <p id={messageId} className="confirm-dialog-message">{request.message}</p>
        <div className="popup-actions">
          <button type="button" className="pill pill-quiet" onClick={() => onSettle(false)}>취소</button>
          {/* Enter confirms, as it did with window.confirm. */}
          <button type="button" className={`pill ${request.danger ? 'pill-danger' : 'pill-primary'}`} data-autofocus onClick={() => onSettle(true)}>
            {request.confirmLabel}
          </button>
        </div>
      </div>
    </Modal>
  );
}
