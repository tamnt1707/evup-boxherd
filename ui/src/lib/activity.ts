/** Reads the parts of Claude Code's stream-json events that show progress. */

export type Step = { kind: 'text'; text: string } | { kind: 'tool'; tool: string; detail: string };

interface Block {
  type?: string;
  text?: string;
  name?: string;
  input?: Record<string, unknown>;
}

export function steps(lines: unknown[]): Step[] {
  const out: Step[] = [];
  for (const line of lines) {
    const event = line as { type?: string; message?: { content?: unknown } } | null;
    const content = event?.message?.content;
    if (event?.type !== 'assistant' || !Array.isArray(content)) continue;
    for (const block of content as Block[]) {
      if (block.type === 'text' && block.text) out.push({ kind: 'text', text: block.text });
      if (block.type === 'tool_use' && block.name) {
        const input = block.input ?? {};
        const detail = ['command', 'file_path', 'url', 'pattern']
          .map((key) => input[key])
          .find((v) => typeof v === 'string');
        out.push({ kind: 'tool', tool: block.name, detail: detail ?? '' });
      }
    }
  }
  return out;
}
