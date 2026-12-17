import { describe, expect, it } from 'vitest';
import { filesOutsideReport, otherFiles, proofArtifactId } from './proof';

describe('proofArtifactId', () => {
  it('reads the id of an artifact link', () => {
    expect(proofArtifactId('/api/artifacts/0a1b2c')).toBe('0a1b2c');
  });
  it('treats every other reference as unresolved', () => {
    for (const src of ['.ship/g/verify/3/1-after.png', '1-after.png', '/api/artifacts/', '/api/artifacts/a/b', 'https://x/api/artifacts/a', 'data:image/png;base64,AA', '', null, undefined]) {
      expect(proofArtifactId(src)).toBeNull();
    }
  });
});

describe('filesOutsideReport', () => {
  const table = '| Before | After |\n| --- | --- |\n| ![before](/api/artifacts/a) | ![after](/api/artifacts/b) |';

  it('leaves nothing when the report shows every attached file', () => {
    expect(filesOutsideReport(table, ['a', 'b'])).toEqual([]);
  });
  it('keeps only the files the report does not show, in attached order', () => {
    expect(filesOutsideReport(table, ['c', 'a', 'd', 'b'])).toEqual(['c', 'd']);
  });
  it('counts raw <img> tags as shown', () => {
    expect(filesOutsideReport('<p><img alt="x" src="/api/artifacts/a"></p>\n\nText <img src=\'/api/artifacts/b\'>', ['a', 'b', 'c'])).toEqual(['c']);
  });
  it('reads only an <img> src attribute, not one that ends in src', () => {
    expect(filesOutsideReport('<img data-src="/api/artifacts/a" src="x.png">', ['a'])).toEqual(['a']);
  });
  it('does not count plain links, code or unresolved images as shown', () => {
    const report = '[open](/api/artifacts/a)\n\n`/api/artifacts/b`\n\n![x](c.png) ![y](/api/artifacts/c/x)';
    expect(filesOutsideReport(report, ['a', 'b', 'c'])).toEqual(['a', 'b', 'c']);
  });
  it('lists a duplicated attachment once', () => {
    expect(filesOutsideReport('', ['a', 'a', 'b'])).toEqual(['a', 'b']);
  });
  it('treats a missing report as showing nothing', () => {
    expect(filesOutsideReport(undefined, ['a'])).toEqual(['a']);
  });
});

describe('otherFiles', () => {
  const art = (id: string, name: string) => ({ id, ticketId: 1, runId: 1, name, mime: 'text/html', size: 1, createdAt: '' });

  it('names each file the report does not show from its stored record', () => {
    expect(otherFiles('![s](/api/artifacts/a)', ['h', 'a', 'l'], [art('h', '1-report.html'), art('a', '1-after.png'), art('l', 'run.log')])).toEqual([
      { id: 'h', name: '1-report.html' },
      { id: 'l', name: 'run.log' },
    ]);
  });
  it('leaves nothing when the report shows every attached file', () => {
    expect(otherFiles('![s](/api/artifacts/a)', ['a'], [art('a', '1-after.png')])).toEqual([]);
  });
  it('marks a file whose stored record is gone as unnamed', () => {
    expect(otherFiles('', ['x'])).toEqual([{ id: 'x', name: null }]);
  });
});
