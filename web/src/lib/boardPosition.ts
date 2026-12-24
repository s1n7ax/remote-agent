// Where each project's board was left, so coming back to it from another
// screen or after a reload finds the same place. A new browser session starts
// at the first column with tickets again.

import type { Status } from './types';

export interface BoardPosition {
  /** The columns' sideways scroll. */
  x: number;
  /** Each column's own scroll. */
  y: Partial<Record<Status, number>>;
}

const key = (projectId: number) => `ra-board/${projectId}`;

/** Where the project's board was left; undefined when it was not open in this session. */
export function boardPosition(projectId: number): BoardPosition | undefined {
  try {
    return JSON.parse(sessionStorage.getItem(key(projectId)) ?? 'null') ?? undefined;
  } catch {
    return undefined; // storage unavailable
  }
}

export function rememberBoard(projectId: number, at: BoardPosition): void {
  try {
    sessionStorage.setItem(key(projectId), JSON.stringify(at));
  } catch {
    // storage unavailable: the board opens at its first column with tickets
  }
}
