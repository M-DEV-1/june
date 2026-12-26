/** The "Your own model server" row: where any server with the common chat API is set, tried and saved. Settings and first-run setup draw it. */
import { useState } from "react";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { errorMessage, useModelServerMutation, type SetupView } from "./api";

/** Input: GET /setup and the model kept for the server. Output: the row. A key box left empty keeps the saved key while the address stays the same. */
export function ModelServer({ setup, model: savedModel = "" }: { setup: SetupView; model?: string }) {
  const [send, { isLoading }] = useModelServerMutation();
  const [typedAddress, setAddress] = useState<string>();
  const [typedModel, setModel] = useState<string>();
  const [key, setKey] = useState("");
  const [models, setModels] = useState<string[]>([]);
  const [said, setSaid] = useState("");
  const address = typedAddress ?? setup.model_server ?? "";
  const model = typedModel ?? savedModel;

  const go = async (save: boolean) => {
    setSaid(save ? "" : "Asking it for its models…");
    try {
      const r = await send({ address, model, key, save }).unwrap();
      if (save) setKey("");
      else setModels(r.models ?? []);
      setSaid(save ? "Saved." : `It answers. Models: ${(r.models ?? []).join(", ")}`);
    } catch (e) {
      setSaid(errorMessage(e) || "June isn't answering. Try again in a moment.");
    }
  };
  return (
    <form
      className="flex flex-col gap-2"
      onSubmit={(e) => {
        e.preventDefault();
        void go(true);
      }}
    >
      <div className="text-ui">Your own model server</div>
      <p className="text-meta text-muted-foreground">Ollama, llama-server, vLLM, LM Studio, OpenRouter or anything with the same API. While it is chosen, June hands its questions and notes to no other AI. Talking to June out loud still goes to Gemini, and coding jobs go to the tool that runs them.</p>
      <div className="flex gap-2">
        <Input value={address} onChange={(e) => setAddress(e.target.value)} placeholder="Address" aria-label="Server address" spellCheck={false} />
        <Button type="button" variant="outline" size="lg" onClick={() => setAddress("http://127.0.0.1:11434/v1")}>Ollama</Button>
      </div>
      <Input value={model} onChange={(e) => setModel(e.target.value)} list="server-models" placeholder="Model" aria-label="Server model" spellCheck={false} />
      <datalist id="server-models">{models.map((m) => <option key={m} value={m} />)}</datalist>
      <Input type="password" value={key} onChange={(e) => setKey(e.target.value)} placeholder={setup.model_server_key ? "Key saved" : "Key, if it needs one"} aria-label="Server key" autoComplete="off" />
      <div className="flex items-center gap-2">
        <Button type="button" variant="outline" disabled={isLoading || !address.trim()} onClick={() => void go(false)}>Test</Button>
        <Button type="submit" disabled={isLoading}>Save</Button>
        <span role="status" className="min-w-0 break-words text-meta text-muted-foreground">{said}</span>
      </div>
    </form>
  );
}
