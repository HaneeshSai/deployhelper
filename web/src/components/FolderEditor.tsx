import type { EnvVar, PartKind, ScanFolder } from '../types'
import PartIcon, { KIND_LABEL } from './PartIcon'
import EnvRows from './EnvRows'

// What the person decided for one folder of the repository.
export type FolderChoice = {
  folder: ScanFolder
  kind: PartKind | 'skip'
  buildCmd: string
  startCmd: string
  outputDir: string
  domain: string
  www: boolean
  env: EnvVar[]
}

export function choiceFrom(f: ScanFolder): FolderChoice {
  return {
    folder: f,
    kind: f.kind,
    buildCmd: f.buildCmd,
    startCmd: f.startCmd,
    outputDir: f.outputDir || 'dist',
    domain: '',
    www: false,
    env: f.env.map((e) => ({ ...e })),
  }
}

const KINDS: (PartKind | 'skip')[] = ['frontend', 'backend', 'build', 'skip']

// One folder: pick what it is, then (for anything deployed) check its commands, give it a
// domain and its environment variables.
export default function FolderEditor({ choice, onChange }: { choice: FolderChoice; onChange: (c: FolderChoice) => void }) {
  const set = (patch: Partial<FolderChoice>) => onChange({ ...choice, ...patch })
  const f = choice.folder
  const on = choice.kind !== 'skip'

  return (
    <div className={`folder-card${on ? ' on' : ''}`}>
      <div className="head">
        <PartIcon kind={choice.kind} />
        <div style={{ minWidth: 0 }}>
          <div className="name">{f.path === '.' ? '/ (repository root)' : `${f.path}/`}</div>
          <div className="why">
            {f.name !== f.path && f.path !== '.' ? `${f.name} · ` : ''}
            {f.why}
          </div>
        </div>
        <div className="segmented" role="radiogroup" aria-label={`What is ${f.path}?`}>
          {KINDS.map((k) => (
            <button
              key={k}
              type="button"
              role="radio"
              aria-checked={choice.kind === k}
              className={`${choice.kind === k ? 'on' : ''} ${k}`}
              onClick={() => {
                const patch: Partial<FolderChoice> = { kind: k }
                if (k === 'frontend' && !choice.outputDir) patch.outputDir = 'dist'
                set(patch)
              }}
            >
              {KIND_LABEL[k]}
            </button>
          ))}
        </div>
      </div>

      {on && (
        <div className="details">
          {choice.kind !== 'build' && (
            <div className="grid-3">
              <label className="field">
                Domain <span className="hint">optional, you can add it later</span>
                <input
                  value={choice.domain}
                  onChange={(e) => set({ domain: e.target.value.trim().toLowerCase() })}
                  placeholder={choice.kind === 'backend' ? 'api.example.com' : 'app.example.com'}
                  spellCheck={false}
                />
              </label>
              <label className="field check" style={{ alignSelf: 'end', paddingBottom: 10 }}>
                <input type="checkbox" checked={choice.www} onChange={(e) => set({ www: e.target.checked })} disabled={!choice.domain} />
                Also www.
              </label>
            </div>
          )}
          {choice.kind === 'backend' && (
            <label className="field">
              Start command <span className="hint">runs inside {f.path === '.' ? 'the repository' : `${f.path}/`}; the port is set for you in PORT</span>
              <input value={choice.startCmd} onChange={(e) => set({ startCmd: e.target.value })} spellCheck={false} placeholder="node dist/server.js" />
            </label>
          )}
          {choice.kind === 'frontend' && (
            <label className="field">
              Build output folder <span className="hint">the folder the build writes the site to, inside {f.path === '.' ? 'the repository' : `${f.path}/`}</span>
              <input value={choice.outputDir} onChange={(e) => set({ outputDir: e.target.value })} spellCheck={false} placeholder="dist" />
            </label>
          )}
          <label className="field">
            Build command <span className="hint">one command per line, run inside the folder</span>
            <textarea rows={Math.max(1, choice.buildCmd.split('\n').length)} value={choice.buildCmd} onChange={(e) => set({ buildCmd: e.target.value })} spellCheck={false} />
          </label>
          {choice.kind !== 'build' && (
            <div className="field">
              <span className="field-label">
                Environment variables{' '}
                <span className="hint">
                  {choice.kind === 'frontend' ? 'used while building (VITE_…, REACT_APP_…)' : 'read from .env.example when there is one; fill in the real values'}
                </span>
              </span>
              <EnvRows value={choice.env} onChange={(env) => set({ env })} />
            </div>
          )}
        </div>
      )}
    </div>
  )
}
