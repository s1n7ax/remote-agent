import { onMount } from 'svelte';
import { api, subscribe } from './api';
import { errorText } from './format';
import type { Board } from './types';

/**
 * A project's board, reloaded when the project changes and on every live
 * update of its tickets. Call it while a component initialises; onload runs
 * after each load.
 */
export function liveBoard(projectId: () => number, onload?: (board: Board) => void) {
  let board = $state<Board | null>(null);
  let error = $state<string | null>(null);

  async function load() {
    const id = projectId();
    try {
      const b = await api.board(id);
      if (id !== projectId()) return; // the project changed meanwhile; its own load answers
      board = b;
      error = null;
      onload?.(b);
    } catch (e) {
      if (id === projectId()) error = errorText(e);
    }
  }

  $effect(() => {
    void projectId();
    board = null;
    load();
  });

  onMount(() => {
    let reload: ReturnType<typeof setTimeout> | undefined;
    const stop = subscribe((ev) => {
      if ((ev.type === 'board' || ev.type === 'ticket') && ev.projectId === projectId()) {
        clearTimeout(reload);
        reload = setTimeout(load, 250);
      }
    });
    return () => {
      clearTimeout(reload);
      stop();
    };
  });

  return {
    get board() {
      return board;
    },
    get error() {
      return error;
    },
    load,
  };
}
