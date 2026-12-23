/*
 * The command lines that do what the Jobs screen does, written to be pasted:
 * whatever a person or a machine put into them reaches boxherd as text and
 * runs nothing.
 */
import { t } from './i18n';
import type { JobState } from './types';

/** Installs the command on a macOS or Linux machine, from the latest release. */
export const INSTALL_CLI =
  'curl -fsSL https://raw.githubusercontent.com/tamnt1707/evup-boxherd/main/scripts/get.sh | sh';

/** A terminal may obey these, even between quotes; line breaks and tabs stay. */
// eslint-disable-next-line no-control-regex
const CONTROLS = /[\x00-\x08\x0b-\x1f\x7f-\x9f]/g;

/** What a POSIX shell reads as it is written. */
const PLAIN = /^[A-Za-z0-9_@][A-Za-z0-9_.:@/-]*$/;

export function quote(value: string): string {
  const clean = value.replace(CONTROLS, '');
  return PLAIN.test(clean) ? clean : `'${clean.replaceAll("'", `'\\''`)}'`;
}

/** A command line; an argument that looks like a flag is kept from being one. */
function line(verb: string, args: string[], flags: string[]): string {
  const values = args.map(quote);
  const words = args.some((a) => a.replace(CONTROLS, '').startsWith('-'))
    ? [...flags, '--', ...values]
    : [...values, ...flags];
  return ['boxherd', verb, ...words].join(' ');
}

export function runCommand(draft: {
  target: string;
  prompt: string;
  name: string;
  model: string;
  worktree: boolean;
}): string {
  const name = draft.name.trim();
  return line(
    'run',
    [draft.target || t('ui.cli.target'), draft.prompt || t('ui.cli.prompt')],
    [
      ...(name ? ['--name', quote(name)] : []),
      ...(draft.model ? ['--model', quote(draft.model)] : []),
      ...(draft.worktree && draft.target.includes(':') ? ['--worktree'] : []),
    ],
  );
}

/** What can be done with a job in this state. */
export function jobCommands(job: string, state: JobState, flags: string[] = []): string[] {
  const of = (verb: string, ...more: string[]) => line(verb, [job, ...more], flags);
  return state === 'running'
    ? [of('wait'), of('logs'), of('stop')]
    : [of('reply', t('ui.cli.message')), of('logs')];
}

/** A note to hand to an agent. Agents read English, whatever the screen shows. */
export function agentNote(job: string, machine: string, state: JobState): string {
  return [
    `Boxherd job ${JSON.stringify(job)} runs on the machine ${JSON.stringify(machine)}. Its state was "${state}".`,
    'Drive it from the host with these commands:',
    ...jobCommands(job, state, ['--json']),
    '`boxherd help` lists the other commands.',
  ].join('\n');
}
