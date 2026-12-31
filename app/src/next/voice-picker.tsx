/** The voice list of the Voice settings page: a search and two filters over Google's voice library, one press to switch and a play button to hear a voice first. */

import { useMemo, useState, type KeyboardEvent } from "react";
import { Loader2, Play } from "lucide-react";

import { Button } from "@/components/ui/button";

import { errorStatus, useSetLiveModelMutation, useSetVoiceMutation, useVoiceLibraryQuery, useVoicesQuery } from "./api";
import { ui, useAppDispatch } from "./store";

/** The most rows drawn, so a key press stays quick with thousands of voices. */
const SHOWN = 40;

const languages = new Intl.DisplayNames(["en"], { type: "language" });
const languageName = (code: string) => languages.of(code.split("-")[0]) ?? code;

const FILTER = "h-10 rounded-md bg-background text-read text-muted-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring/50";

/** Text as words with a space before each, so a search matches the start of a word. */
const spaced = (text: string) => ` ${text.toLowerCase().replace(/[^\p{L}\p{M}\p{N}]+/gu, " ").trim()}`;

/** Google's voices called what a person would call them. */
const WHO: Record<string, string> = { female: "woman", male: "man" };

/** Every voice June can list, the one in use, and the live model. The daemon's studio rows are always listed, with the library's details where it has them. */
function useVoices() {
  const { data } = useVoicesQuery();
  const library = useVoiceLibraryQuery();
  const all = useMemo(() => {
    const studio = new Map((data?.voices ?? []).filter((v) => v.studio).map((v) => [v.name.toLowerCase(), v]));
    const list = (library.data ?? []).map((v) => ({ ...v, studio: studio.delete(v.id.toLowerCase()) }));
    for (const v of studio.values()) list.push({ id: v.name, name: v.name, language: "", accent: "", gender: "", pitch: "", description: v.trait, studio: true });
    return list.map((v) => ({ ...v, text: spaced(`${v.name} ${v.accent} ${v.language && languageName(v.language)} ${v.gender} ${WHO[v.gender] ?? ""} ${v.description}`) }));
  }, [library.data, data]);
  const current = data?.voices.find((v) => v.current)?.name ?? "";
  const known = all.find((v) => v.id.toLowerCase() === current.toLowerCase());
  return { data, library, all, current, known };
}

/** The voice in use by name and accent, for its row on the first Settings page. */
export function useVoiceName(): string {
  const { current, known } = useVoices();
  return known ? [known.name, known.accent].filter(Boolean).join(", ") : current ? "Library voice" : "";
}

/** The Voice page's list. Input: the voice being played, and how to play one. */
export function VoicePicker({ playing, onPlay }: { playing?: string; onPlay: (id: string) => void }) {
  const dispatch = useAppDispatch();
  const { data, library, all, current, known } = useVoices();
  const [setVoice] = useSetVoiceMutation();
  const [setModel] = useSetLiveModelMutation();
  const [search, setSearch] = useState("");
  const [language, setLanguage] = useState("");
  const [gender, setGender] = useState("");

  const codes = useMemo(() => [...new Set(all.filter((v) => v.language).map((v) => v.language.split("-")[0]))].sort((a, b) => languageName(a).localeCompare(languageName(b))), [all]);

  const model = data?.models.find((m) => m.current);
  const able = data?.models.find((m) => m.library);
  const studioOnly = !!model && !model.library;
  const unheard = studioOnly && !!current && !data?.voices.some((v) => v.current && v.studio);

  const words = spaced(search).split(" ").filter(Boolean);
  const found = all.filter((v) => (!studioOnly || v.studio) && (!language || v.language.split("-")[0] === language) && (!gender || v.gender === gender) && words.every((w) => v.text.includes(` ${w}`)));
  // The voice in use leads the list while nothing is filtered out, listed even when the library that names it has not answered.
  if (!words.length && !language && !gender) {
    found.sort((a, b) => Number(b === known) - Number(a === known));
    if (current && !known) found.unshift({ id: current, name: "Library voice", language: "", accent: "", gender: "", pitch: "", description: "", studio: false, text: "" });
  }

  const failed = (text: string) => () => dispatch(ui.noticed({ text, kind: "error" }));
  const pick = (id: string) => setVoice(id).unwrap().catch(failed("Could not change the voice"));
  const switchModel = () => able && setModel(able.name).unwrap().catch(failed("Could not change the voice model"));

  // The arrows walk the voices, and Enter in the search takes the first one.
  const keys = (e: KeyboardEvent<HTMLDivElement>) => {
    const target = e.target as HTMLElement;
    const searching = target.getAttribute("type") === "search";
    if (e.key === "Enter" && searching && found[0]) void pick(found[0].id);
    if ((e.key !== "ArrowDown" && e.key !== "ArrowUp") || !(searching || target.dataset.voice)) return;
    e.preventDefault();
    const rows = [...e.currentTarget.querySelectorAll<HTMLElement>("input[type=search], button[data-voice]")];
    rows[rows.indexOf(target) + (e.key === "ArrowDown" ? 1 : -1)]?.focus();
  };

  return (
    <div onKeyDown={keys}>
      <div className="mb-4 flex flex-wrap items-center gap-x-5 gap-y-2">
        <input autoFocus type="search" aria-label="Search voices" placeholder="Name, accent or language" value={search} onChange={(e) => setSearch(e.target.value)} className="h-10 min-w-60 flex-1 rounded-lg bg-muted px-3.5 text-read outline-none focus-visible:ring-2 focus-visible:ring-ring/50" />
        <select aria-label="Language" value={language} onChange={(e) => setLanguage(e.target.value)} className={FILTER}>
          <option value="">Any language</option>
          {codes.map((c) => (
            <option key={c} value={c}>
              {languageName(c)}
            </option>
          ))}
        </select>
        <select aria-label="Gender" value={gender} onChange={(e) => setGender(e.target.value)} className={FILTER}>
          <option value="">Any voice</option>
          <option value="female">Woman</option>
          <option value="male">Man</option>
        </select>
      </div>
      {unheard ? <p className="mb-2 text-ui text-muted-foreground">{model.label} cannot speak the voice you picked, so June uses a studio voice.</p> : null}
      {studioOnly && able ? (
        <div className="mb-2 flex items-center justify-between gap-4 text-ui text-muted-foreground">
          <span>More voices need another model.</span>
          <Button variant="outline" size="sm" onClick={() => void switchModel()}>
            Switch to {able.label}
          </Button>
        </div>
      ) : null}
      {library.isError ? <p className="mb-2 text-ui text-muted-foreground">{errorStatus(library.error) === 503 ? "The voice library needs a Gemini key. Add one under Models and accounts." : "Could not get Google's voice library. The studio voices still work."}</p> : null}
      {library.isLoading ? <p className="mb-2 text-ui text-muted-foreground">Getting Google's voice library…</p> : null}
      <ul>
        {found.slice(0, SHOWN).map((v) => {
          const mine = v.id.toLowerCase() === current.toLowerCase();
          return (
            <li key={v.id} className="flex items-center gap-4 border-t">
              <button type="button" data-voice={v.id} title={v.description} aria-current={mine} onClick={() => void pick(v.id)} className="min-h-14 min-w-0 flex-1 rounded-md text-left outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring">
                <span className={`text-read ${mine ? "font-semibold" : ""}`}>{v.name}</span>
                <span className="ml-2.5 text-ui text-muted-foreground">{[v.accent, WHO[v.gender] ?? v.gender, v.pitch].filter(Boolean).join(", ") || v.description}</span>
              </button>
              {mine ? <span className="text-ui text-muted-foreground">In use</span> : null}
              <Button variant="ghost" size="icon" aria-label={`Play ${v.name}`} disabled={!!playing} onClick={() => onPlay(v.id)}>
                {playing === v.id ? <Loader2 className="animate-spin" /> : <Play className="fill-current" />}
              </Button>
            </li>
          );
        })}
      </ul>
      <p className="mt-4 text-ui text-muted-foreground">{found.length === 0 ? "No voice matches." : found.length > SHOWN ? `${SHOWN} of ${found.length} voices. Search to narrow them.` : `${found.length} voices`}</p>
    </div>
  );
}
