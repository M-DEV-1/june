/** The Voice row of Settings and the picker it opens: the current voice by name, a search and two filters over Google's voice library, one press to switch and a play button to hear a voice first. */

import { useMemo, useRef, useState, type KeyboardEvent } from "react";
import { ChevronDown, Loader2, Play } from "lucide-react";

import { Button } from "@/components/ui/button";

import { errorStatus, useSetLiveModelMutation, useSetVoiceMutation, useVoiceLibraryQuery, useVoicesQuery } from "./api";
import { ui, useAppDispatch } from "./store";

/** The most rows drawn, so a key press stays quick with thousands of voices. */
const SHOWN = 40;

const languages = new Intl.DisplayNames(["en"], { type: "language" });
const languageName = (code: string) => languages.of(code.split("-")[0]) ?? code;

const FIELD = "h-7 rounded-md border bg-transparent px-2 text-ui outline-none focus-visible:ring-2 focus-visible:ring-ring/50";

/** Text as words with a space before each, so a search matches the start of a word. */
const spaced = (text: string) => ` ${text.toLowerCase().replace(/[^\p{L}\p{M}\p{N}]+/gu, " ").trim()}`;

export function VoicePicker({ playing, onPlay }: { playing?: string; onPlay: (id: string) => void }) {
  const dispatch = useAppDispatch();
  const { data } = useVoicesQuery();
  const library = useVoiceLibraryQuery();
  const [setVoice] = useSetVoiceMutation();
  const [setModel] = useSetLiveModelMutation();
  const [open, setOpen] = useState(false);
  const [search, setSearch] = useState("");
  const [language, setLanguage] = useState("");
  const [gender, setGender] = useState("");

  const trigger = useRef<HTMLButtonElement>(null);

  // The daemon's studio rows are always listed, with the library's details where it has them.
  const all = useMemo(() => {
    const studio = new Map((data?.voices ?? []).filter((v) => v.studio).map((v) => [v.name.toLowerCase(), v]));
    const list = (library.data ?? []).map((v) => ({ ...v, studio: studio.delete(v.id.toLowerCase()) }));
    for (const v of studio.values()) list.push({ id: v.name, name: v.name, language: "", accent: "", gender: "", pitch: "", description: v.trait, studio: true });
    return list.map((v) => ({ ...v, text: spaced(`${v.name} ${v.accent} ${v.language && languageName(v.language)} ${v.gender} ${v.description}`) }));
  }, [library.data, data]);
  const codes = useMemo(() => [...new Set(all.filter((v) => v.language).map((v) => v.language.split("-")[0]))].sort((a, b) => languageName(a).localeCompare(languageName(b))), [all]);

  const current = data?.voices.find((v) => v.current)?.name ?? "";
  const known = all.find((v) => v.id.toLowerCase() === current.toLowerCase());
  const label = known ? [known.name, known.accent, known.gender].filter(Boolean).join(", ") : current ? "Library voice" : "not set";

  const model = data?.models.find((m) => m.current);
  const able = data?.models.find((m) => m.library);
  const studioOnly = !!model && !model.library;
  const unheard = studioOnly && !!current && !data?.voices.some((v) => v.current && v.studio);

  const words = spaced(search).split(" ").filter(Boolean);
  const found = all.filter((v) => (!studioOnly || v.studio) && (!language || v.language.split("-")[0] === language) && (!gender || v.gender === gender) && words.every((w) => v.text.includes(` ${w}`)));
  // The voice in use leads the list while nothing is filtered out.
  if (!words.length && !language && !gender) found.sort((a, b) => Number(b === known) - Number(a === known));

  const failed = (text: string) => () => dispatch(ui.noticed({ text, kind: "error" }));
  const pick = (id: string) => setVoice(id).unwrap().catch(failed("Could not change the voice"));
  const switchModel = () => able && setModel(able.name).unwrap().catch(failed("Could not change the voice model"));

  // Escape closes, the arrows walk the voices, and Enter in the search takes the first one.
  const keys = (e: KeyboardEvent<HTMLDivElement>) => {
    if (!open) return;
    const target = e.target as HTMLElement;
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      setOpen(false);
      trigger.current?.focus();
      return;
    }
    const searching = target.getAttribute("type") === "search";
    if (e.key === "Enter" && searching && found[0]) void pick(found[0].id);
    if ((e.key !== "ArrowDown" && e.key !== "ArrowUp") || !(searching || target.dataset.voice)) return;
    e.preventDefault();
    const rows = [...e.currentTarget.querySelectorAll<HTMLElement>("input[type=search], button[data-voice]")];
    rows[rows.indexOf(target) + (e.key === "ArrowDown" ? 1 : -1)]?.focus();
  };

  const play = (id: string, name: string) => (
    <Button variant="ghost" size="icon-sm" aria-label={`Play ${name}`} disabled={!!playing} onClick={() => onPlay(id)}>
      {playing === id ? <Loader2 className="animate-spin" /> : <Play />}
    </Button>
  );

  return (
    <div onKeyDown={keys}>
      <div className="flex items-center justify-between gap-6 px-3.5 py-2.5">
        <div className="min-w-0">
          <div className="text-ui">Voice</div>
          <div className="mt-0.5 text-meta text-muted-foreground">{unheard ? `${model.label} cannot speak it, so June uses a studio voice.` : "A change is heard from the next call."}</div>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <Button ref={trigger} variant="ghost" size="sm" aria-label="Voice" aria-expanded={open} className="gap-1 px-1.5 font-normal" onClick={() => setOpen(!open)}>
            {label}
            <ChevronDown className={`opacity-60 ${open ? "rotate-180" : ""}`} />
          </Button>
          {current ? play(current, known?.name ?? "current voice") : null}
        </div>
      </div>
      {open ? (
        <div className="border-t px-3.5 py-2.5">
          <div className="flex gap-2">
            <input autoFocus type="search" aria-label="Search voices" placeholder="Name, accent, language…" value={search} onChange={(e) => setSearch(e.target.value)} className={`min-w-0 flex-1 ${FIELD}`} />
            <select aria-label="Language" value={language} onChange={(e) => setLanguage(e.target.value)} className={`${FIELD} bg-background`}>
              <option value="">Any language</option>
              {codes.map((c) => (
                <option key={c} value={c}>
                  {languageName(c)}
                </option>
              ))}
            </select>
            <select aria-label="Gender" value={gender} onChange={(e) => setGender(e.target.value)} className={`${FIELD} bg-background`}>
              <option value="">Any voice</option>
              <option value="female">Female</option>
              <option value="male">Male</option>
            </select>
          </div>
          {studioOnly && able ? (
            <div className="mt-2 flex items-center justify-between gap-4 text-meta text-muted-foreground">
              <span>More voices need another model.</span>
              <Button variant="outline" size="sm" onClick={() => void switchModel()}>
                Switch to {able.label}
              </Button>
            </div>
          ) : null}
          {library.isError ? <p className="mt-2 text-meta text-muted-foreground">{errorStatus(library.error) === 503 ? "The voice library needs a Gemini key. Add one under Brain." : "Could not get Google's voice library. The studio voices still work."}</p> : null}
          {library.isLoading ? <p className="mt-2 text-meta text-muted-foreground">Getting Google's voice library…</p> : null}
          <ul className="mt-2 grid max-h-64 grid-cols-1 gap-x-4 overflow-y-auto sm:grid-cols-2">
            {found.slice(0, SHOWN).map((v) => (
              <li key={v.id} className="flex items-center gap-1">
                <button type="button" data-voice={v.id} title={v.description} aria-current={v.id === known?.id} onClick={() => void pick(v.id)} className="min-w-0 flex-1 rounded-md px-1.5 py-1 text-left hover:bg-muted">
                  <span className="flex items-center gap-1.5 text-ui">
                    {v.name}
                    {v.id === known?.id ? <span className="size-1.5 rounded-full bg-foreground" /> : null}
                  </span>
                  <span className="block truncate text-meta text-muted-foreground">{[v.accent, v.gender, v.pitch].filter(Boolean).join(" · ") || v.description}</span>
                </button>
                {play(v.id, v.name)}
              </li>
            ))}
          </ul>
          <p className="mt-2 text-meta text-muted-foreground">{found.length === 0 ? "No voice matches." : found.length > SHOWN ? `${SHOWN} of ${found.length} voices. Search to narrow them.` : `${found.length} voices`}</p>
        </div>
      ) : null}
    </div>
  );
}
