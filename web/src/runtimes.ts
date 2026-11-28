export const RUNTIME_PRESETS: Record<string, { installCmd: string; buildCmd: string; startCmd: string }> = {
  node: { installCmd: 'npm install', buildCmd: '', startCmd: 'npm start' },
  'node-prisma': {
    installCmd: 'npm install && npx prisma migrate deploy',
    buildCmd: 'npm run build',
    startCmd: 'npm run start',
  },
  java: { installCmd: '', buildCmd: './mvnw clean package -DskipTests', startCmd: 'java -jar target/app.jar' },
  static: { installCmd: 'npm install', buildCmd: 'npm run build', startCmd: '' },
  go: { installCmd: '', buildCmd: 'go build -o app .', startCmd: './app' },
  rust: { installCmd: '', buildCmd: 'cargo build --release', startCmd: './target/release/app' },
  python: {
    installCmd: 'python3 -m venv .venv && .venv/bin/pip install -r requirements.txt',
    buildCmd: '',
    startCmd: '.venv/bin/python app.py',
  },
  bun: { installCmd: 'bun install', buildCmd: '', startCmd: 'bun run start' },
  custom: { installCmd: '', buildCmd: '', startCmd: '' },
}

export const RUNTIME_OPTIONS: { value: string; label: string }[] = [
  { value: 'node', label: 'Node' },
  { value: 'node-prisma', label: 'Node + Prisma' },
  { value: 'java', label: 'Java' },
  { value: 'static', label: 'Frontend (static build, served by Caddy)' },
  { value: 'go', label: 'Go' },
  { value: 'rust', label: 'Rust' },
  { value: 'python', label: 'Python' },
  { value: 'bun', label: 'Bun' },
  { value: 'custom', label: 'Custom (enter your own commands)' },
]
