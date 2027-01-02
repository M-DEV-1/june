/** The Settings screen: a first page of ten rows, and the pages they open for the voice, the models and accounts, what runs on this computer, and use, storage and version. Every value is read from the daemon and every control writes through the route that owns the setting, except the theme, which both windows share through localStorage. */

import { Fragment, useDeferredValue, useState } from "react";
import { ChevronDown } from "lucide-react";

import { readHide, storeHide, type Hide } from "../shared/hide";
import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Switch } from "@/components/ui/switch";
import {
  errorMessage,
  errorStatus,
  errorWord,
  useBrainsQuery,
  useComponentsQuery,
  useHabitsQuery,
  usePickBrainMutation,
  usePreviewVoiceMutation,
  useRoutinesQuery,
  useRulesQuery,
  useSaveSettingsMutation,
  useSetLiveModelMutation,
  useSettingsQuery,
  useSetupQuery,
  useUpdateQuery,
  useUsageQuery,
  useVoicesQuery,
  SEARCH_PROVIDERS,
  type LiveModel,
  type ProviderLimits,
  type SettingsChange,
  type SettingsView,
  type Usage,
  type UsageWindow,
} from "./api";
import { bytes, cachedInput, compact, hhmm, hotkeyKeys, modelEffort, perQuestion, tokens, took } from "./format";
import { ModelServer } from "./model-server";
import { AutostartSwitch, BrainChoices, GeminiKey } from "./onboarding";
import { FeatureList, useFeaturesUnderWay } from "./onboarding-features";
import { Blank, BrainPicker, Group, NO_SHORTCUT, ON_WINDOWS, useHotkeyUnavailable } from "./parts";
import { OwnPage } from "./routines";
import { Heading, Line, Page } from "./settings-parts";
import { settings as settingsUi, ui, useAppDispatch, useAppSelector, type Theme, type SettingsPage } from "./store";
import { UpdateStatus } from "./update";
import { useVoiceName, VoicePicker } from "./voice-picker";

/** The keys the installer registers, drawn when the daemon reports no accelerator of its own. */
const INSTALLED_HOTKEY = ["Ctrl", "Alt", "Space"];

/** What to do before June can answer at all, drawn only while the daemon still says none of the ways of answering text is set up. Input: none — it reads GET /settings itself, so it can sit at the top of Settings without being passed anything. Output: the panel, or nothing once the daemon reports an empty step list. The daemon's own steps say which file and which command; the panel offers the same ways first-run setup does instead, none of which needs a terminal or a text editor. */
export function FirstRunPanel() {
  const { data: daemon } = useSettingsQuery();
  if (!daemon?.first_run?.steps?.length) return null;
  return <SetUpCard lead="June needs a brain before it can answer." />;
}

/** The chat page's card while GET /brains lists no brain signed in: the ways June can be given one, the same as first-run setup's. Input: none. Output: the card. */
export function NoBrainPanel() {
  return <SetUpCard lead="No brain is signed in on this computer." />;
}

/** The card both set-up panels draw. Input: the sentence under the heading. Output: the card, with the logins June found and the Gemini key box under it. */
function SetUpCard({ lead }: { lead: string }) {
  const { data: setup } = useSetupQuery();
  return (
    <div>
      <h2 className="text-doc text-foreground">June can't answer yet</h2>
      <p className="mt-1.5 mb-5 text-read text-muted-foreground">{lead} The quickest is a key from Google — free to get, and it also lets you talk to June out loud.</p>
      <BrainChoices geminiKey={setup?.gemini_key ?? false} />
    </div>
  );
}

/** One label-and-value line in the machine block, shaped like a settings Row: a noun for a label, the sentence fragment that used to be the label as the subtitle under it, and the value on the right. Input: the label, the phrase under it when there is one, the value, and whether the value is something the machine chose rather than prose. Output: the line, or nothing when there is no value, so a field the daemon could not fill draws no row. The value wraps onto as many lines as it needs — a data directory or a model name can run long, and a truncated one would say nothing that its own hover tooltip had to finish. */
function Fact({ label, hint, value, mono }: { label: string; hint?: string; value: string; mono?: boolean }) {
  if (!value) return null;
  return (
    <div className="flex items-start justify-between gap-6 px-3.5 py-2">
      <div className="min-w-0 shrink-0">
        <div className="text-ui">{label}</div>
        {hint ? <div className="mt-0.5 text-meta text-muted-foreground">{hint}</div> : null}
      </div>
      {mono ? (
        <code className="min-w-0 break-words text-right font-mono text-[0.92em]">{value}</code>
      ) : (
        <span className="min-w-0 break-words text-right text-ui">{value}</span>
      )}
    </div>
  );
}

/** What the daemon is running and what it has written down. Input: the /settings answer. Output: the block. */
function Machine({ s }: { s: SettingsView }) {
  const started = new Date(s.daemon_started);
  // With no embedding model the value is a sentence about what search falls back to, not a model id, so it stays in the body face.
  const noEmbeddings = s.embed_model === "none";
  return (
    <section>
      <Heading>This machine</Heading>
      <Group>
        <div className="divide-y">
          <Fact label="Model" hint="answers with" value={s.brain} mono />
          <Fact label="Embeddings" hint="understands meaning with" value={noEmbeddings ? "nothing — search is words only" : s.embed_model} mono={!noEmbeddings} />
          <Fact label="Live voice" hint="talks through" value={s.voice_model} mono />
          <Fact label="Location" hint="everything is kept in" value={s.data_dir} mono />
          <Fact label="What it has written" value={`${bytes(s.store_bytes)} of memory · ${bytes(s.recordings_bytes)} of audio · ${bytes(s.models_bytes)} of models`} />
          <Fact label="Audio kept for" value={s.keep_audio_days < 0 ? "as long as you leave it there" : `${s.keep_audio_days} days`} />
          <Fact label="Running since" value={Number.isNaN(started.getTime()) ? "" : `${hhmm(s.daemon_started)}, build ${s.version}`} />
        </div>
      </Group>
    </section>
  );
}

/** The sentence the daemon sent with a failure. Input: whatever the mutation rejected with. Output: the plain-text body it carried, trimmed to one line, or "" when it carried none — RTK Query puts a text/plain error body in data and reports the status as PARSING_ERROR, since it expected JSON. */
function errorSentence(e: unknown): string {
  if (!e || typeof e !== "object" || !("data" in e)) return "";
  const data = (e as { data: unknown }).data;
  if (typeof data !== "string") return "";
  const line = data.split("\n")[0].trim();
  return line.length > 200 ? line.slice(0, 200) + "…" : line;
}

/** Why a voice could not be played, in words. Input: what the preview rejected with, and whether a Gemini key is saved. Output: the sentence. A 503 means no speaker or no key, and the daemon's sentence for the second names a file and a variable, so the window says both in its own words: told apart by the error word a newer daemon sends, then by the daemon's sentence, then by whether a key is saved at all. Anything else keeps the daemon's own sentence — a spent daily allowance, a line the model refused — since that is the one that says what happened. */
function previewProblem(e: unknown, geminiKey: boolean): string {
  const said = errorMessage(e) || errorSentence(e);
  if (errorStatus(e) !== 503) return said || "Could not play that voice";
  const word = errorWord(e);
  if (word === "no_speaker" || /speaker/i.test(said)) return "This machine has no speaker to play it through";
  if (word === "no_key" || /gemini|key/i.test(said) || !geminiKey) return "Hearing a voice needs a Gemini key. Add one under Models and accounts.";
  return "This machine has no speaker to play it through";
}

/** The Voice page: the voice list, and the live model as one quiet line under it. */
function VoicePage({ onBack }: { onBack: () => void }) {
  const dispatch = useAppDispatch();
  const { data: setup } = useSetupQuery();
  const geminiKey = setup?.gemini_key;
  const { data } = useVoicesQuery();
  const models = data?.models ?? [];
  const [setLiveModel] = useSetLiveModelMutation();
  const [previewVoice, { isLoading, originalArgs }] = usePreviewVoiceMutation();
  const currentModel = models.find((m) => m.current);

  const pickModel = async (model: LiveModel) => {
    try {
      await setLiveModel(model.name).unwrap();
    } catch {
      dispatch(ui.noticed({ text: "Could not change the voice model", kind: "error" }));
    }
  };

  const preview = async (id: string) => {
    try {
      await previewVoice(id).unwrap();
    } catch (e) {
      dispatch(ui.noticed({ text: previewProblem(e, geminiKey ?? true), kind: "error" }));
    }
  };

  return (
    <Page title="Voice" onBack={onBack}>
      {/* Said before the play button is pressed rather than after: with no key, talking out loud and hearing a voice you have not played before both need one. */}
      {geminiKey === false ? <p className="mb-3 text-ui text-muted-foreground">Talking to June out loud, and hearing a voice you haven't played before, need a Gemini key. Add one under Models and accounts.</p> : null}
      <VoicePicker playing={isLoading ? originalArgs : undefined} onPlay={(id) => void preview(id)} />
      {models.length > 0 ? (
        <div className="mt-3 flex items-center gap-1 text-ui text-muted-foreground">
          Talks through
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="ghost" size="sm" aria-label="Model" className="gap-1 px-1.5 font-normal">
                {currentModel ? currentModel.label : "not set"}
                <ChevronDown className="opacity-60" />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="start" className="w-72">
              {models.map((m) => (
                <DropdownMenuItem key={m.name} onClick={() => void pickModel(m)} className="flex-col items-start gap-0">
                  <span className={m.current ? "font-semibold" : undefined}>{m.label}</span>
                  <span className="text-meta text-muted-foreground">{m.trait}</span>
                </DropdownMenuItem>
              ))}
            </DropdownMenuContent>
          </DropdownMenu>
          <span>A change is heard from the next call.</span>
        </div>
      ) : null}
    </Page>
  );
}

/** The four number columns of one usage-table row: calls, in, out, total. Module scope — it closes over nothing but its own argument, so there is no reason to rebuild it on every render. */
function cells(r: { calls: number; input_tokens: number; output_tokens: number; total_tokens: number }) {
  return (
    <>
      <td className="py-1.5 text-right tabular-nums">{tokens(r.calls)}</td>
      <td className="py-1.5 text-right tabular-nums">{tokens(r.input_tokens)}</td>
      <td className="py-1.5 text-right tabular-nums">{tokens(r.output_tokens)}</td>
      <td className="py-1.5 text-right tabular-nums">{tokens(r.total_tokens)}</td>
    </>
  );
}

/** What a ledger row calls the model a call ran on. Input: the provider and the model the daemon filed. Output: the model, or "default model" when the call named none and the daemon filed it under the provider's own name instead — an unpinned Antigravity run is filed as model "agy", which drew a model row reading exactly like the provider row above it. */
function usageModel(provider: string, model: string): string {
  return !model || model === provider ? "default model" : model;
}

/** One window of the ledger as a table: a row per provider with that provider's models under it. Input: the window and the line to show when nothing was spent in it. Output: the table, or that one line. */
function UsageTable({ window: w, empty }: { window: UsageWindow; empty: string }) {
  const providers = w?.providers ?? [];
  if (!providers.length) return <p className="text-ui text-muted-foreground">{empty}</p>;
  return (
    <div className="overflow-x-auto">
      <table className="w-full min-w-[26rem] text-ui">
        <thead>
          <tr className="border-b text-meta text-muted-foreground">
            <th className="py-1.5 text-left font-normal">Provider</th>
            <th className="py-1.5 text-right font-normal">Calls</th>
            <th className="py-1.5 text-right font-normal">In</th>
            <th className="py-1.5 text-right font-normal">Out</th>
            <th className="py-1.5 text-right font-normal">Total</th>
          </tr>
        </thead>
        <tbody>
          {providers.map((p) => (
            <Fragment key={p.provider}>
              <tr className="border-b">
                <td className="py-1.5 font-medium">{p.provider}</td>
                {cells(p)}
              </tr>
              {(w.models ?? [])
                .filter((m) => m.provider === p.provider)
                .map((m) => (
                  <tr key={`${p.provider}-${m.model}`} className="border-b text-muted-foreground">
                    <td className="py-1.5 pl-4">{usageModel(m.provider, m.model)}</td>
                    {cells(m)}
                  </tr>
                ))}
            </Fragment>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** One of the figures at the head of the ledger. Input: the figure and what it counts. Output: the pair, the number above the word. */
function Figure({ value, label }: { value: string; label: string }) {
  return (
    <div>
      <div className="text-figure tabular-nums">{value}</div>
      <div className="mt-0.5 text-meta text-muted-foreground">{label}</div>
    </div>
  );
}

/** Adds up one window of the ledger. Input: the window. Output: its calls and its tokens across every provider in it. */
function totals(w?: UsageWindow): { calls: number; tokens: number } {
  return (w?.providers ?? []).reduce((sum, p) => ({ calls: sum.calls + (p.calls || 0), tokens: sum.tokens + (p.total_tokens || 0) }), { calls: 0, tokens: 0 });
}

/** The web search providers' own plan allowances, one block per engine branch() can reach the web through. Input: the limits map GET /usage carries, keyed by provider id and holding brains alongside the search engines. Output: the section, or null when the daemon reported no search provider at all — which is what a machine with neither EXA_API_KEY nor TAVILY_API_KEY set answers, and also what one that simply has not searched this month answers.
 *
 * This exists because a search is the one call in the ledger that costs no tokens. It spends a request against a monthly plan, so the four token tables draw Exa and Tavily as rows of zeros and the count has nowhere else to appear. The daemon already works both figures out — Exa's from its own ledger, Tavily's off that provider's usage endpoint — and each one's source line says which, because the two numbers are not read the same way and a person comparing them should know that.
 */
function SearchSpend({ limits }: { limits?: Record<string, ProviderLimits> }) {
  const found = SEARCH_PROVIDERS.map((id) => [id, limits?.[id]] as const).filter(([, p]) => p && p.limits.length > 0);
  if (!found.length) return null;
  return (
    <div role="group" aria-label="Web search">
      <h3 className="mb-2 text-ui font-medium">Web search</h3>
      <div className="flex flex-col gap-4">
        {found.map(([id, provider]) => (
          <div key={id} className="flex flex-col gap-1">
            <span className="text-ui">{id.charAt(0).toUpperCase() + id.slice(1)}</span>
            {provider!.limits.map((l) => {
              // used_fraction is 0 when no ceiling for this provider is known, which the daemon means as "there is no bar to draw" rather than "nothing was spent" — see exaProviderLimits in internal/ipc/usage.go. The source line below carries the call count either way, so that case loses no number.
              const pct = Math.round(l.used_fraction * 100);
              return (
                <Fragment key={l.window}>
                  {l.used_fraction > 0 ? (
                    <div className="flex items-baseline justify-between gap-3 text-meta text-muted-foreground">
                      <span>{l.window === "monthly" ? "Monthly" : l.window}</span>
                      <span>{pct}%</span>
                    </div>
                  ) : null}
                  {l.used_fraction > 0 ? (
                    <div className="h-[3px] w-full overflow-hidden rounded-full bg-muted">
                      <div
                        data-testid={`search-bar-${id}-${l.window}`}
                        className={`h-full rounded-full ${l.used_fraction >= 0.9 ? "bg-destructive" : "bg-primary"}`}
                        style={{ width: `${Math.min(100, Math.max(0, pct))}%` }}
                      />
                    </div>
                  ) : null}
                  <p className="text-meta text-muted-foreground">{l.source}</p>
                </Fragment>
              );
            })}
          </div>
        ))}
      </div>
    </div>
  );
}

/** The token ledger: the figures saying what has been spent and what one question costs, the week as a bar a day, and then the tables and the call log behind them. Input: what GET /usage answered and whether it answered at all. Output: the section; a machine that has never called a provider gets one sentence rather than four empty tables.
 *
 * The daemon reports counts and never a price, so what a question costs is said in tokens rather than in money; putting a currency here would mean this window carrying its own price list for every provider, which would be wrong the day a provider changes one.
 */
export function UsageLedger({ usage, up }: { usage?: Usage; up: boolean }) {
  const spent = usage && (usage.today.providers.length > 0 || usage.week.providers.length > 0 || usage.recent.length > 0);
  if (!spent) return <Blank up={up} empty="Nothing asked yet" hint="No tokens have been spent on this machine. Ask June something and what it cost appears here." />;
  const max = (usage.days ?? []).reduce((m, d) => Math.max(m, d.total_tokens || 0), 0);
  const today = totals(usage.today);
  const week = totals(usage.week);
  // The priciest of the calls actually drawn below, which is what each row's bar is scaled against.
  const maxRecent = (usage.recent ?? []).reduce((m, c) => Math.max(m, c.total_tokens || 0), 0);
  // How much of what was sent the provider answered out of its own cache. Only drawn once a daemon actually reports the figure; until then the window says nothing rather than claiming nothing was cached.
  const cache = cachedInput(usage.recent ?? []);
  // The plan's own allowance, when the daemon reports one. Past four fifths is worth one quiet line, because the next thing a person does is decide whether to keep asking.
  const budget = usage.budget_used_fraction;
  const tight = typeof budget === "number" && budget > 0.8;
  return (
    <div className="flex flex-col gap-8">
      <div>
        <div className="flex flex-wrap gap-x-12 gap-y-5 border-b pb-5">
          <Figure value={compact(today.tokens)} label="today" />
          <Figure value={tokens(today.calls)} label={today.calls === 1 ? "call today" : "calls today"} />
          <Figure value={compact(week.tokens)} label="this week" />
          <Figure value={compact(perQuestion(week.tokens, week.calls))} label="a call, this week" />
        </div>
        {usage.most_for && today.tokens > 0 ? <p className="mt-3 text-ui">{`June used ${tokens(today.tokens)} tokens today, most of them for ${usage.most_for}.`}</p> : null}
        {cache.has && cache.input > 0 ? (
          <p className="mt-3 text-meta text-muted-foreground">
            Of {tokens(cache.input)} tokens sent in the calls below, {tokens(cache.cached)} came back out of the provider's cache and {tokens(Math.max(0, cache.input - cache.cached))} were read
            afresh.
          </p>
        ) : null}
        {tight ? (
          <p role="status" className="mt-3 text-meta text-work">
            {Math.round((budget as number) * 100)}% of this plan's allowance has gone.
          </p>
        ) : null}
        {usage.days?.length ? (
          <div className="mt-6 flex items-end gap-2">
            {usage.days.map((d) => {
              const label = new Date(`${d.day}T00:00:00`);
              const name = Number.isNaN(label.getTime()) ? d.day : label.toLocaleDateString(undefined, { weekday: "short" });
              // A percentage resolves only against a parent of a stated height, which is why the bar sits in a box of its own 72px tall rather than in the column that also holds the two labels; the whole day's column would otherwise be auto-height and every bar would come out at nothing. A day with anything spent at all keeps 2px, so a quiet day reads as quiet rather than as a day the daemon was off.
              const share = max > 0 ? Math.max(d.total_tokens ? 2 : 0, Math.round(((d.total_tokens || 0) / max) * 72)) : 0;
              return (
                <div key={d.day} className="flex flex-1 flex-col items-center gap-1.5" title={`${d.day}: ${tokens(d.total_tokens)} tokens over ${tokens(d.calls)} calls`}>
                  <span className="text-micro text-muted-foreground">{compact(d.total_tokens)}</span>
                  <div className="flex h-[72px] w-full items-end">
                    <div className="w-full rounded-xs bg-primary/30" style={{ height: `${share}px` }} />
                  </div>
                  <span className="text-micro text-muted-foreground">{name}</span>
                </div>
              );
            })}
          </div>
        ) : null}
      </div>
      <div>
        <h3 className="mb-2 text-ui font-medium">Today</h3>
        <UsageTable window={usage.today} empty="Nothing spent today." />
      </div>
      <div>
        <h3 className="mb-2 text-ui font-medium">Last seven days</h3>
        <UsageTable window={usage.week} empty="Nothing spent this week." />
      </div>
      <SearchSpend limits={usage.limits} />
      <div>
        <h3 className="mb-2 text-ui font-medium">Recent calls</h3>
        {/* Each row is already one whole question, not one round of it: the daemon sums a turn's tokens over every round of its tool loop before it ever files a row (see TokenUsage in internal/agent/ask.go and recordTokenUse in internal/ipc/ipc.go), so In/Out/Total here are what that question cost end to end. What the daemon does not carry yet is how many rounds a question took — TurnTrace has no round counter, so that count is not drawn here rather than guessed from tool-call counts, which would undercount a round that called more than one tool. The bar behind Total is that row's share of the priciest row in this list, so an expensive question is the tall bar rather than a number a person has to read every row to compare. */}
        {usage.recent?.length ? (
          // Fixed layout gives every column the share of the table's width its header names below, so a long question wraps onto more lines in its own cell instead of stretching the table and squeezing In/Out/Total/Took into each other — a real question can run to a full sentence, not the short fixture text auto layout is normally proven against.
          <div className="overflow-x-auto">
            <table className="w-full min-w-[30rem] table-fixed text-ui">
              <thead>
                <tr className="border-b text-meta text-muted-foreground">
                  <th className="w-14 py-1.5 text-left font-normal">Time</th>
                  <th className="py-1.5 text-left font-normal">Provider</th>
                  <th className="w-20 py-1.5 text-right font-normal">In</th>
                  <th className="w-20 py-1.5 text-right font-normal">Out</th>
                  <th className="w-20 py-1.5 text-right font-normal">Total</th>
                  <th className="w-14 py-1.5 text-right font-normal">Took</th>
                </tr>
              </thead>
              <tbody>
                {usage.recent.map((c) => {
                  const share = maxRecent > 0 ? Math.round(((c.total_tokens || 0) / maxRecent) * 100) : 0;
                  return (
                    <tr key={c.id} className="border-b align-top">
                      <td className="py-1.5 tabular-nums text-muted-foreground">{hhmm(c.when)}</td>
                      <td className="break-words py-1.5">
                        <span className="font-medium">{c.provider}</span> <span className="text-muted-foreground">{[c.model && usageModel(c.provider, c.model), c.channel].filter(Boolean).join(" · ")}</span>
                        {c.question ? <div className="text-meta text-muted-foreground">{c.question}</div> : null}
                      </td>
                      <td className="py-1.5 text-right tabular-nums">{tokens(c.input_tokens)}</td>
                      <td className="py-1.5 text-right tabular-nums">{tokens(c.output_tokens)}</td>
                      <td
                        data-testid={`cost-bar-${c.id}`}
                        className="py-1.5 text-right tabular-nums"
                        style={{ backgroundImage: `linear-gradient(to left, color-mix(in srgb, var(--primary) 18%, transparent) 0 ${share}%, transparent ${share}%)` }}
                      >
                        {tokens(c.total_tokens)}
                      </td>
                      <td className="py-1.5 text-right tabular-nums text-muted-foreground">{took(c.duration_ms)}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        ) : (
          <p className="text-ui text-muted-foreground">No calls yet.</p>
        )}
      </div>
    </div>
  );
}

/** A press that opens a page: the true state in a few words, then a chevron. */
function Opens({ label, state, onOpen }: { label: string; state: string; onOpen: () => void }) {
  return (
    <button type="button" aria-label={label} onClick={onOpen} className="flex min-h-14 w-full items-center justify-between gap-6 border-t text-left text-read outline-none first:border-t-0 focus-visible:ring-2 focus-visible:ring-ring">
      <span>{label}</span>
      <span className="text-muted-foreground">{state} ›</span>
    </button>
  );
}

/** The first page of Settings: ten rows in three groups. Input: how to open one of the other pages. */
function FirstPage({ open }: { open: (page: SettingsPage) => void }) {
  const dispatch = useAppDispatch();
  const theme = useAppSelector((s) => s.settings.theme);
  const { data: daemon } = useSettingsQuery();
  const { data: setup } = useSetupQuery();
  const { data: brainList } = useBrainsQuery();
  const { data: routines } = useRoutinesQuery();
  const { data: rules } = useRulesQuery();
  const { data: habits } = useHabitsQuery();
  const { data: components } = useComponentsQuery();
  const underWay = useFeaturesUnderWay();
  const { data: update } = useUpdateQuery();
  const voice = useVoiceName();
  const [saveSettings] = useSaveSettingsMutation();
  const hotkeyGone = useHotkeyUnavailable();
  const [hide, setHide] = useState(readHide);
  // The daemon reads the accelerator live off gsettings; the keys the installer registers are the fallback for a daemon that reports none.
  const live = hotkeyKeys(daemon?.hotkey ?? "");
  const keys = live.length ? live : INSTALLED_HOTKEY;

  const brains = brainList?.brains ?? [];
  const signedIn = brains.filter((b) => b.signed_in).length;
  const thinks = brainList?.automatic ? "Automatic" : (brains.find((b) => b.default)?.name ?? "");
  const count = (n: number, word: string) => `${n} ${word}${n === 1 ? "" : "s"}`;
  const habitCount = (rules?.length ?? 0) + (habits?.filter((h) => h.state === "on").length ?? 0);
  const features = components?.features ?? [];
  const ready = features.filter((f) => f.state === "installed" || f.state === "external").length;
  const local = underWay.length ? "Downloading" : components?.restart_pending ? "Restart June to finish" : features.length ? `${ready} of ${features.length} ready` : "";
  const version = update?.available ? `June ${update.latest} is out` : update?.state === "failed" ? "Could not check for updates" : update ? "Up to date" : (setup?.version ?? "");
  const noKey = setup?.gemini_key === false;

  return (
    <Page title="Settings">
      {/* Nothing else on this page matters while June cannot answer, so the ways to fix it go above the first group and disappear on their own once the daemon reports nothing left to set up. */}
      {daemon?.first_run?.steps?.length ? (
        <div className="mt-4">
          <FirstRunPanel />
        </div>
      ) : null}
      <Heading>June</Heading>
      <div>
        <Opens label="Voice" state={voice} onOpen={() => open("voice")} />
        <Opens label="Thinks with" state={brainList && !signedIn ? "Nothing signed in" : thinks} onOpen={() => open("models")} />
        <Opens label="What June does on its own" state={routines ? `${count(routines.length, "routine")}, ${count(habitCount, "habit")}` : ""} onOpen={() => open("own")} />
      </div>

      <Heading>This computer</Heading>
      <div>
        <Line label="Look">
          {/* Manual activation: an arrow key moves along the three without changing the window's colours until Enter or Space picks one. */}
          <Tabs value={theme} activationMode="manual" onValueChange={(v) => dispatch(settingsUi.themePicked(v as Theme))}>
            <TabsList aria-label="Look" variant="line" className="gap-3">
              {(["light", "dark", "system"] as const).map((t) => (
                <TabsTrigger key={t} value={t} className="text-read font-normal capitalize after:hidden data-active:font-semibold">
                  {t}
                </TabsTrigger>
              ))}
            </TabsList>
          </Tabs>
        </Line>
        <Line label="Hide the bar" hint={hide !== "always" ? undefined : hotkeyGone ? NO_SHORTCUT : `${keys.join(" ")} brings it back`}>
          <Tabs value={hide} activationMode="manual" onValueChange={(v) => (storeHide(v as Hide), setHide(v as Hide))}>
            <TabsList aria-label="Hide the bar" variant="line" className="gap-3">
              {([["never", "Never"], ["calls", "While recording a call"], ["always", "Always"]] as const).map(([when, says]) => (
                <TabsTrigger key={when} value={when} disabled={when === "always" && hotkeyGone} className="text-read font-normal after:hidden data-active:font-semibold">
                  {says}
                </TabsTrigger>
              ))}
            </TabsList>
          </Tabs>
        </Line>
        {/* Another program holding the keys leaves them doing nothing, so the row says so, and where June opens from instead, rather than drawing keys that will not work. */}
        <Line label="Open June with" hint={hotkeyGone ? NO_SHORTCUT : undefined}>
          <span className={`text-ui text-muted-foreground ${hotkeyGone ? "line-through" : ""}`}>{keys.join(" ")}</span>
        </Line>
        {setup ? (
          <Line label={ON_WINDOWS ? "Start with Windows" : "Start when you log in"}>
            <AutostartSwitch on={setup.autostart} label={ON_WINDOWS ? "Start with Windows" : "Start when you log in"} />
          </Line>
        ) : null}
        {daemon?.meetings_offer ? (
          // The daemon starts its call watcher only when offering was on as it started (cmd/daemon.go), and meetings_enabled says whether it is running; Ask to Off holds at once, Off to Ask only from the next start, so the row says so rather than looking as if it took.
          <Line label="Ask to record calls" hint={daemon.meetings_offer === "ask" && !daemon.meetings_enabled ? "June starts asking the next time it starts" : undefined}>
            <Switch
              checked={daemon.meetings_offer === "ask"}
              aria-label="Ask to record calls"
              onCheckedChange={(on) =>
                void saveSettings({ meetings_offer: on ? "ask" : "off" })
                  .unwrap()
                  .catch(() => dispatch(ui.noticed({ text: "Could not change that setting", kind: "error" })))
              }
            />
          </Line>
        ) : (
          <Line label="Ask to record calls">
            <span className="text-read text-muted-foreground">{daemon?.meetings_enabled ? "On" : "Off"}</span>
          </Line>
        )}
      </div>

      <Heading>Rarely needed</Heading>
      <div>
        <Opens label="Models and accounts" state={brainList ? `${signedIn} signed in${noKey ? ", no Gemini key" : ""}` : ""} onOpen={() => open("models")} />
        <Opens label="What runs on this computer" state={local} onOpen={() => open("local")} />
        <Opens label="Use, storage and version" state={version} onOpen={() => open("use")} />
      </div>
    </Page>
  );
}

/** The Models and accounts page: which AI answers and on which model, the Gemini key, the owner's own server, the coding tool and what happens when one cannot answer. */
function ModelsPage({ onBack }: { onBack: () => void }) {
  const dispatch = useAppDispatch();
  const { data: daemon, isError } = useSettingsQuery();
  const { data: setup } = useSetupQuery();
  const { data: brainList } = useBrainsQuery();
  const brains = brainList?.brains ?? [];
  const [pickBrain] = usePickBrainMutation();
  const [saveSettings] = useSaveSettingsMutation();
  const [serverOpen, setServerOpen] = useState(false);

  const pickModel = async (brain: string, model: string) => {
    try {
      // default false: choosing a brain's model remembers it for that brain and leaves which brain answers alone.
      await pickBrain({ brain, model, default: false }).unwrap();
    } catch {
      dispatch(ui.noticed({ text: "Could not change the model", kind: "error" }));
    }
  };

  /** Writes one of the daemon's settings, and says on the rail when it did not go through. */
  const save = async (change: SettingsChange) => {
    try {
      await saveSettings(change).unwrap();
    } catch {
      dispatch(ui.noticed({ text: "Could not change that setting", kind: "error" }));
    }
  };

  return (
    <Page title="Models and accounts" onBack={onBack}>
      <div>
        {brains.length > 0 ? (
          <Line label="Default" hint="Answers a chat that names none">
            <BrainPicker current="" brains={brains} automatic={brainList?.automatic} />
          </Line>
        ) : (
          <p className="py-3 text-read text-muted-foreground">{isError ? "Not connected." : "No brains reported."}</p>
        )}
        {brains.filter((b) => b.signed_in || !setup || (b.id !== "gemini" && b.id !== "server")).map((b) => (
          <Line key={b.id} label={b.name} hint={b.signed_in ? `Signed in${b.account ? `, ${b.account}` : ""}${b.default && !brainList?.automatic ? ", in use" : ""}` : "Not signed in"}>
            {b.signed_in ? (
              <div className="flex flex-wrap justify-end gap-x-4">
                {(b.models ?? []).length === 0 ? (
                  <span className="text-ui text-muted-foreground">no model choice</span>
                ) : (
                  // "" leads the row as the brain's own default: a brain nobody pinned a model for runs on it, and pressing it is the way back after pinning one. The owner's server has no default of its own.
                  [...(b.id === "server" ? [] : [""]), ...b.models].map((m) => (
                    <button
                      key={m || "default"}
                      type="button"
                      aria-pressed={m === b.model}
                      onClick={() => void pickModel(b.id, m)}
                      className={`min-h-9 rounded-sm text-read outline-none focus-visible:ring-2 focus-visible:ring-ring ${m === b.model ? "font-semibold" : "text-muted-foreground hover:text-foreground"}`}
                    >
                      {m ? modelEffort(m).model : "Its default"}
                      {/* Antigravity publishes one model id per effort, so the suffix is drawn as its own word. */}
                      {m && modelEffort(m).effort ? <span className="ml-1 opacity-60">· {modelEffort(m).effort}</span> : null}
                    </button>
                  ))
                )}
              </div>
            ) : null}
          </Line>
        ))}
        {/* A daemon too old to answer GET /setup cannot take a key or a server from here at all. */}
        {setup ? (
          <>
            <div className="border-t py-3">
              <GeminiKey saved={setup.gemini_key} manage />
            </div>
            {serverOpen ? (
              <div className="border-t py-3">
                <ModelServer setup={setup} model={brains.find((b) => b.id === "server")?.model} />
              </div>
            ) : (
              <Line label="Your own server" hint={setup.model_server || "Ollama, LM Studio, OpenRouter and the like"}>
                <Button variant="secondary" onClick={() => setServerOpen(true)}>
                  {setup.model_server ? "Change" : "Set up"}
                </Button>
              </Line>
            )}
          </>
        ) : null}
        {daemon?.code_tools?.length ? (
          <Line label="Coding tool" hint="What June runs coding work with">
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="ghost" size="sm" aria-label="Coding tool" className="gap-1 px-1.5 font-normal">
                  {daemon.code_tool || "the one I used last"}
                  <ChevronDown className="opacity-60" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                {["", ...daemon.code_tools].map((t) => (
                  <DropdownMenuItem key={t} onClick={() => void save({ code_tool: t })} className={t === (daemon.code_tool ?? "") ? "font-semibold" : undefined}>
                    {t || "the one I used last"}
                  </DropdownMenuItem>
                ))}
              </DropdownMenuContent>
            </DropdownMenu>
          </Line>
        ) : null}
      </div>

      <Heading>When it can't answer</Heading>
      <div>
        {daemon?.allow_fallback !== undefined ? (
          // The daemon reads this for background work only (agent.DutyFallbackAllowed), so the hint promises nothing about questions.
          <Line label="Try my other signed-in AIs" hint="For tidying notes and writing up calls. It can use up your other plans.">
            <Switch checked={daemon.allow_fallback} aria-label="Try my other signed-in AIs" onCheckedChange={(on) => void save({ allow_fallback: on })} />
          </Line>
        ) : null}
        <Line label="Show how much of my Claude plan is used" hint="Reads your Claude Code login's usage from an undocumented Anthropic address">
          <Switch checked={daemon?.claude_usage_from_login ?? true} aria-label="Show Claude plan usage" onCheckedChange={(on) => void save({ claude_usage_from_login: on })} />
        </Line>
      </div>
    </Page>
  );
}

/** The Use, storage and version page. */
function UsePage({ onBack }: { onBack: () => void }) {
  const dispatch = useAppDispatch();
  const { data: daemon, isError } = useSettingsQuery();
  const { data: setup } = useSetupQuery();
  const { data: usage } = useUsageQuery();
  // The ledger is far below what the window shows, so it is drawn after the first screenful.
  const settled = useDeferredValue(true, false);
  const [saveSettings] = useSaveSettingsMutation();
  return (
    <Page title="Use, storage and version" onBack={onBack}>
      <Line label="Version">
        <UpdateStatus version={setup?.version || daemon?.version || ""} />
      </Line>
      {daemon?.update_check !== undefined ? (
        <Line label="Check for updates" hint="Once a day, June asks GitHub whether a newer version is out">
          <Switch
            checked={daemon.update_check}
            aria-label="Check for updates"
            onCheckedChange={(on) =>
              void saveSettings({ update_check: on })
                .unwrap()
                .catch(() => dispatch(ui.noticed({ text: "Could not change that setting", kind: "error" })))
            }
          />
        </Line>
      ) : null}
      {daemon ? <Machine s={daemon} /> : null}
      <Heading>Token use</Heading>
      <p className="mb-4 text-ui text-muted-foreground">Counts, not prices.</p>
      {settled ? <UsageLedger usage={usage} up={!isError} /> : null}
    </Page>
  );
}

/** The Settings screen: the first page, or the page one of its rows opened. */
export function SettingsScreen() {
  const dispatch = useAppDispatch();
  const page = useAppSelector((s) => s.ui.settingsPage);
  const show = (to: SettingsPage) => void dispatch(ui.settingsPageShown(to));
  const back = () => show("");
  if (page === "voice") return <VoicePage onBack={back} />;
  if (page === "models") return <ModelsPage onBack={back} />;
  if (page === "local")
    return (
      <Page title="What runs on this computer" onBack={back}>
        <p className="mb-4 text-ui text-muted-foreground">These run on this PC, not online.</p>
        <FeatureList manage />
      </Page>
    );
  if (page === "use") return <UsePage onBack={back} />;
  if (page === "own") return <OwnPage onBack={back} />;
  return <FirstPage open={show} />;
}
