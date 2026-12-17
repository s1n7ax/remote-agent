import { Lexer, walkTokens } from 'marked';
import type { Artifact } from './types';

const ARTIFACT_PATH = /^\/api\/artifacts\/([A-Za-z0-9_-]+)$/;

/** The artifact id a proof report image points at, or null when the image is unresolved. */
export function proofArtifactId(src: string | null | undefined): string | null {
  const m = ARTIFACT_PATH.exec(src ?? '');
  return m ? m[1] : null;
}

/** The artifact ids of every image the report shows: markdown images and raw <img> tags. */
function reportImageIds(report: string): Set<string> {
  const ids = new Set<string>();
  const add = (src: string | null | undefined) => {
    const id = proofArtifactId(src);
    if (id) ids.add(id);
  };
  walkTokens(Lexer.lex(report, { gfm: true }), (token) => {
    if (token.type === 'image') add(token.href);
    else if (token.type === 'html') {
      for (const m of token.text.matchAll(/<img\b[^>]*?\ssrc\s*=\s*["']?([^"'\s>]+)/gi)) add(m[1]);
    }
  });
  return ids;
}

/** The proof's attached files the report doesn't show, in attached order. */
export function filesOutsideReport(report: string | null | undefined, files: string[]): string[] {
  const shown = reportImageIds(report ?? '');
  return [...new Set(files)].filter((id) => !shown.has(id));
}

/** A proof file the report doesn't show; `name` is null when its stored record is gone. */
export interface OtherFile {
  id: string;
  name: string | null;
}

/** The proof's attached files the report doesn't show, named from their stored records. */
export function otherFiles(report: string | null | undefined, files: string[], records: Artifact[] = []): OtherFile[] {
  const names = new Map(records.map((a) => [a.id, a.name]));
  return filesOutsideReport(report, files).map((id) => ({ id, name: names.get(id) ?? null }));
}
