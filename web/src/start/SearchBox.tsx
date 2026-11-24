import { type CSSProperties, type KeyboardEvent, useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { searchUrl } from './search.ts';
import { DASHBOARD_HASH } from '../lib/route.ts';
import { getSearchSuggestions } from './search.ts';
import { dipSearch, preparePortal, returnThroughSearch } from '../space/portalTransition.ts';
import { START_EXIT_MS } from '../space/entryTuning.ts';

/** Pause after the last keystroke before asking for suggestions. */
const SUGGEST_DELAY_MS = 120;

/**
 * Sends the query directly to Google without storing search history. Suggestions come from
 * Google autocomplete through the server; Tab/Arrow keys move through them like Google's list.
 */
export function SearchBox({ focusOnMount = false }: { focusOnMount?: boolean }) {
  const [text, setText] = useState('');
  // What the user typed; `text` shows the highlighted suggestion instead while one is active.
  const [typed, setTyped] = useState('');
  const [suggestions, setSuggestions] = useState<{ query: string; list: string[] }>({ query: '', list: [] });
  const [active, setActive] = useState(-1);
  const [open, setOpen] = useState(false);
  const listId = useId();
  const form = useRef<HTMLFormElement>(null);
  const [expansion, setExpansion] = useState<CSSProperties | null>(null);
  const returnController = useRef<AbortController | null>(null);
  const [returning, setReturning] = useState(false);
  useEffect(() => () => returnController.current?.abort(), []);
  // The route changes while the search's dip is still under way; the dashboard's search carries it on.
  useEffect(() => {
    if (expansion === null) return;
    const timer = window.setTimeout(() => { location.hash = DASHBOARD_HASH; }, START_EXIT_MS);
    return () => clearTimeout(timer);
  }, [expansion]);

  useEffect(() => {
    const query = typed.trim();
    if (query === '') return;
    const controller = new AbortController();
    const timer = setTimeout(() => {
      getSearchSuggestions(query, controller.signal).then(
        (list) => setSuggestions({ query: typed, list }),
        // Signed out, offline or Google refused: the box works without suggestions.
        () => { if (!controller.signal.aborted) setSuggestions({ query: typed, list: [] }); },
      );
    }, SUGGEST_DELAY_MS);
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [typed]);

  // Answers for an older query are not shown once the text has changed.
  const list = suggestions.query === typed && typed.trim() !== '' ? suggestions.list : [];
  const shown = open && list.length > 0 && expansion === null && !returning;
  const listRef = useRef<HTMLDivElement>(null);

  // The start screen clips overflow, so the list keeps to the room left under the bar.
  useLayoutEffect(() => {
    const panel = listRef.current;
    const bar = form.current;
    if (!shown || !panel || !bar) return;
    // Measured from the bar: the panel itself is mid entrance animation. 8px gap, 16px margin.
    const room = window.innerHeight - bar.getBoundingClientRect().bottom - 8 - 16;
    panel.style.maxHeight = `${Math.max(room, 120)}px`;
  }, [shown]);
  useLayoutEffect(() => {
    // scrollIntoView would also scroll the overflow-clipped start screen, so only the list moves.
    const panel = listRef.current;
    const option = panel?.children[active];
    if (!panel || !(option instanceof HTMLElement)) return;
    // offsetTop and scrollTop share the panel's padding edge; 8px keeps its inner padding in view.
    const top = option.offsetTop - 8;
    const bottom = option.offsetTop + option.offsetHeight + 8;
    if (top < panel.scrollTop) panel.scrollTop = Math.max(0, top);
    else if (bottom > panel.scrollTop + panel.clientHeight) panel.scrollTop = bottom - panel.clientHeight;
  }, [active]);

  function highlight(index: number) {
    setActive(index);
    setText(list[index] ?? typed);
  }

  function closeList() {
    setOpen(false);
    setActive(-1);
  }

  function moveThroughList(event: KeyboardEvent<HTMLInputElement>) {
    const back = event.key === 'ArrowUp' || (event.key === 'Tab' && event.shiftKey);
    if (!shown && event.key === 'ArrowDown' && !open && list.length > 0) {
      event.preventDefault();
      setOpen(true);
      return;
    }
    if (!shown || !(back || event.key === 'ArrowDown' || event.key === 'Tab')) return;
    // The keystroke that ends a Hangul composition must not move focus before the text settles.
    if (event.nativeEvent.isComposing) {
      if (event.key === 'Tab') event.preventDefault();
      return;
    }
    const next = back ? (active === -1 ? list.length - 1 : active - 1) : active + 1;
    // Tab past either end leaves the box as usual; the arrows wrap through the typed text.
    if (event.key === 'Tab' && (next >= list.length || (back && active === -1))) {
      closeList();
      return;
    }
    event.preventDefault();
    highlight(next >= list.length ? -1 : next);
  }

  function search(query: string) {
    if (expansion !== null || returning) return;
    const trimmed = query.trim();
    if (trimmed === '') return;
    closeList();
    location.assign(searchUrl(trimmed));
  }

  function openDashboard() {
    if (returning) return;
    closeList();
    // The double-click selects text and focuses the bar; neither highlight
    // should travel with the transition.
    window.getSelection()?.removeAllRanges();
    if (document.activeElement instanceof HTMLElement) document.activeElement.blur();
    if (location.hash === DASHBOARD_HASH) {
      if (!form.current || document.querySelector('.portal-widgets')) return;
      const controller = new AbortController();
      returnController.current = controller;
      setReturning(true);
      void returnThroughSearch(form.current, controller.signal).finally(() => {
        if (!controller.signal.aborted) setReturning(false);
      });
      return;
    }
    if (expansion !== null) return;
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
      location.hash = DASHBOARD_HASH;
      return;
    }
    const rect = form.current?.getBoundingClientRect();
    if (!rect) return;
    preparePortal(rect);
    if (form.current) dipSearch(form.current);
    setExpansion({
      left: rect.left, top: rect.top, width: rect.width, height: rect.height,
    });
  }

  return (
    <>
    <form
      ref={form}
      className="search"
      onSubmit={(event) => {
        event.preventDefault();
        search(text);
      }}
    >
      <input
        // biome-ignore lint/a11y/noAutofocus: the start page is a keyboard-driven new tab
        autoFocus={focusOnMount}
        type="search"
        name="q"
        value={text}
        onChange={(event) => {
          setText(event.target.value);
          setTyped(event.target.value);
          setActive(-1);
          setOpen(true);
        }}
        onFocus={() => setOpen(true)}
        onBlur={closeList}
        role="combobox"
        aria-expanded={shown}
        aria-controls={listId}
        aria-autocomplete="list"
        aria-activedescendant={shown && active !== -1 ? `${listId}-${active}` : undefined}
        placeholder="Google에서 검색"
        aria-label="검색"
        autoComplete="off"
        title="더블클릭 또는 Alt+Enter로 대시보드 열기"
        onDoubleClick={openDashboard}
        onKeyDown={(event) => {
          if (event.altKey && event.key === 'Enter') {
            event.preventDefault();
            openDashboard();
            return;
          }
          if (event.key === 'Escape' && shown) {
            event.preventDefault();
            // The text stays as shown; a reopened list then suggests for it.
            setTyped(text);
            closeList();
            return;
          }
          moveThroughList(event);
        }}
      />
      <button type="submit" aria-label="Google 검색">↗</button>
      <div ref={listRef} className="search-suggestions" id={listId} role="listbox" aria-label="추천 검색어" hidden={!shown}>
        {shown && list.map((suggestion, index) => (
          // biome-ignore lint/a11y/useKeyWithClickEvents: the combobox input drives the list from the keyboard
          <div
            key={suggestion}
            id={`${listId}-${index}`}
            role="option"
            tabIndex={-1}
            aria-selected={index === active}
            // Keep focus in the input so the blur does not close the list before the click.
            onMouseDown={(event) => event.preventDefault()}
            onClick={() => search(suggestion)}
          >
            <svg className="search-suggestion-icon" viewBox="0 0 16 16" aria-hidden="true">
              <circle cx="7" cy="7" r="4.5" />
              <path d="m10.5 10.5 3 3" />
            </svg>
            <SuggestionText suggestion={suggestion} typed={typed.trim()} />
          </div>
        ))}
      </div>
    </form>
    {expansion !== null && (
      <div
        className="search-expansion"
        style={expansion}
        aria-hidden="true"
      />
    )}
    </>
  );
}

/** Like Google: the typed part stays quiet and the completion stands out. */
function SuggestionText({ suggestion, typed }: { suggestion: string; typed: string }) {
  const typedPart = suggestion.toLocaleLowerCase().startsWith(typed.toLocaleLowerCase()) ? typed.length : 0;
  return (
    <span className="search-suggestion-text">
      {typedPart > 0 && <span className="search-suggestion-typed">{suggestion.slice(0, typedPart)}</span>}
      {suggestion.slice(typedPart)}
    </span>
  );
}
