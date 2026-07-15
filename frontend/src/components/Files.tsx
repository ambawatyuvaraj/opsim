// Files panel (FRONTEND_SPEC §3): the scenario repo from Gitea, editable in
// Monaco. Saving commits for REAL — repo-check probes credit codified fixes
// (SIMULATION_ENGINE §7.4).
import { useCallback, useEffect, useState } from 'react'
import Editor from '@monaco-editor/react'
import { api, type RepoEntry } from '../api.ts'

export function FilesPanel({ sessionId, repo }: { sessionId: string; repo: string }) {
  const [entries, setEntries] = useState<RepoEntry[]>([])
  const [dir, setDir] = useState('')
  const [file, setFile] = useState<string | null>(null)
  const [content, setContent] = useState('')
  const [dirty, setDirty] = useState(false)
  const [status, setStatus] = useState('')

  const loadDir = useCallback(
    async (d: string) => {
      try {
        const list = await api.repoTree(sessionId, repo, d)
        setEntries(list)
        setDir(d)
      } catch {
        setStatus('repo unavailable')
      }
    },
    [sessionId, repo],
  )

  useEffect(() => {
    void loadDir('')
  }, [loadDir])

  const open = async (path: string) => {
    const f = await api.repoFile(sessionId, repo, path)
    setFile(path)
    setContent(f.content)
    setDirty(false)
    setStatus('')
  }

  const save = async () => {
    if (!file) return
    setStatus('committing…')
    try {
      await api.repoSave(sessionId, repo, file, content)
      setDirty(false)
      setStatus('committed to main')
    } catch (e) {
      setStatus(e instanceof Error ? e.message : 'commit failed')
    }
  }

  const lang = file?.endsWith('.yaml') || file?.endsWith('.yml') ? 'yaml'
    : file?.endsWith('.md') ? 'markdown'
    : file?.endsWith('.py') ? 'python'
    : file?.endsWith('.sh') ? 'shell'
    : 'plaintext'

  return (
    <div style={{ display: 'flex', height: '100%', minHeight: 0 }}>
      <div style={{ width: 230, borderRight: '1px solid var(--hairline)', overflowY: 'auto', padding: '8px 10px' }}>
        <div className="board-rule">{repo}/{dir}</div>
        {dir !== '' && (
          <button className="file-row" onClick={() => void loadDir(dir.split('/').slice(0, -1).join('/'))}>
            <span className="f-icon">▲</span>..
          </button>
        )}
        {entries.map((e) => (
          <button
            key={e.path}
            className="file-row"
            onClick={() => (e.type === 'dir' ? void loadDir(e.path) : void open(e.path))}
          >
            <span className="f-icon">{e.type === 'dir' ? '▸' : '·'}</span>
            {e.path.split('/').pop()}
          </button>
        ))}
      </div>
      <div style={{ flex: 1, display: 'flex', flexDirection: 'column', minWidth: 0 }}>
        <div className="file-toolbar">
          <span className="file-path">{file ?? 'select a file'}{dirty ? ' ·modified' : ''}</span>
          <span className="faint" style={{ fontSize: 11 }}>{status}</span>
          <button className="btn btn-mini btn-primary" disabled={!file || !dirty} onClick={() => void save()}>
            commit &amp; push
          </button>
        </div>
        <div style={{ flex: 1, minHeight: 0 }}>
          {file ? (
            <Editor
              height="100%"
              language={lang}
              theme="vs-dark"
              value={content}
              onChange={(v) => {
                setContent(v ?? '')
                setDirty(true)
              }}
              options={{
                fontFamily: 'IBM Plex Mono, monospace',
                fontSize: 12.5,
                minimap: { enabled: false },
                scrollBeyondLastLine: false,
              }}
            />
          ) : (
            <p className="muted" style={{ padding: 16 }}>
              This is the real repo (from Gitea). Edits committed here are what the evaluator
              counts as a codified fix — live-only changes don&apos;t survive the world.
            </p>
          )}
        </div>
      </div>
    </div>
  )
}
