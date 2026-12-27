# ft-shutdown-check

Lists your **OpenAI fine-tuned models** (`ft:…`) and tells you **when each one stops working**, from a
model list you saved and from the IDs hard-coded in your repositories. No network calls, no API key.

With `-base` it also finds the **base models** named in your code (`gpt-4o`,
`gpt-4.1`, `tts-1`, `claude-opus-4-5`…) that have a published shutdown date.

Companion to the Numoru article
[«Tus modelos fine-tuned de OpenAI ya tienen fecha de caducidad»](https://numoru.com/en/contributions/openai-fine-tuning-cerrado-modelos-ft-caducidad)
and, for base models, to
[«Your AI app may stop responding in January»](https://numoru.com/en/contributions/app-ia-puede-dejar-de-responder-enero-2027).

## Why

OpenAI shut down the self-serve fine-tuning API and the dashboard's Fine-tuning tab on
**2026-12-15** ([deprecations page](https://developers.openai.com/api/docs/deprecations#update-to-openais-self-serve-fine-tuning)).
What that means for a model you already trained:

- It keeps serving inference **until its base model shuts down**. "Fine-tuned versions of the models listed
  above follow the same shutdown schedule as their underlying base models."
- You cannot retrain it, look up its job, or list its checkpoints: `/v1/fine_tuning/jobs` returns HTTP 410.
- Fine-tunes of `gpt-4o`, `gpt-4o-mini`, `gpt-4.1` and `gpt-4.1-mini` snapshots stop on **2027-01-14**; the
  listed replacement, `gpt-6-luna`, is a base model you can no longer fine-tune yourself.
- Fine-tunes of `gpt-4.1-nano-2025-04-14` and `gpt-3.5-turbo-0125` already stopped on 2026-10-23.

The deprecations page tells you to look up a fine-tuned model by its base model ID. This tool does that for
every `ft:` ID you have.

## What it reads

| Input | How to get it |
|---|---|
| `-models models.json` | Save `GET /v1/models` yourself (`curl https://api.openai.com/v1/models -H "Authorization: Bearer $OPENAI_API_KEY" > models.json`), once per project. |
| `dir …` | Any directory: it scans text files for `ft:` model IDs (skips `.git`, `node_modules`, `vendor`, binaries). |
| `-files files.json` | Optional. Save `GET /v1/files?purpose=fine-tune` (and `fine-tune-results`): lists the training and result files still downloadable with `GET /v1/files/{id}/content`, because job history is gone. |
| `-deprecations file.csv` | Optional. A fresher copy of the deprecations table (`model,shutdown_date,replacement,notice_date`). The embedded one was checked on 2026-12-27. |

If `models.json` carries a non-null `shutdown_date` for a fine-tuned model, that date wins over the table.

## Output

| Status | Meaning |
|---|---|
| `shut-down` | Shutdown date reached: requests to this model already fail. |
| `critical` | Shutdown within `-warn` days (default 30). |
| `scheduled` | Shutdown announced, further away. |
| `no-date` | Base model not in the table and no date in `models.json`: nothing announced, or your table is old. |
| `unparsed` | Looks like `ft:` but has no base model field. |
| `other-platform` | Only with `-base`: the ID is routed to Azure, Bedrock or Vertex AI (`azure/gpt-4o`), which set their own dates. No date is given; check that platform's page. |

`-json` and `-md` change the format; `-ci` exits 2 when anything is `shut-down` or `critical`; `-today`
makes runs reproducible.

## Usage

```sh
go install github.com/numoru-ia/ft-shutdown-check/cmd/ft-shutdown-check@latest

ft-shutdown-check -models models.json .                      # inventory + code references
ft-shutdown-check -models models.json -files files.json -md . > ft-report.md
ft-shutdown-check -ci -models models.json .                  # fail the pipeline 30 days before a shutdown
```

## Base models (`-base`)

```sh
ft-shutdown-check -base .                # base models with a shutdown date, plus ft: IDs
ft-shutdown-check -base -ci -warn 60 .   # fail the pipeline 60 days before a shutdown
```

The table covers the OpenAI API, plus the Claude and Gemini API models whose shutdown falls in January 2027:

| Date | Models | Source |
|---|---|---|
| 2027-01-06 | `tts-1`, `tts-1-hd`, `gpt-4o-mini-tts` | [OpenAI](https://developers.openai.com/api/docs/deprecations) |
| 2027-01-14 | `gpt-4o`, `gpt-4o-mini`, `gpt-4.1`, `gpt-4.1-mini` | OpenAI |
| 2027-01-20 | `gpt-realtime`, `gpt-audio` and their mini versions | OpenAI |
| 2027-01-22 | `claude-opus-4-5` | [Anthropic](https://platform.claude.com/docs/en/about-claude/model-deprecations) |
| 2027-01-30 | `gemini-3.1-flash-tts-preview`, `gemini-2.5-flash-preview-tts` (earliest possible date) | [Google](https://ai.google.dev/gemini-api/docs/deprecations) |

Only exact IDs in the table are matched. An ID without a platform prefix is assumed to go to the provider's
own API: if your code calls Azure OpenAI by deployment name, the dates shown do not apply. Mentions in
comments and docs are listed too.

## Demo

```sh
go build -o bin/ ./cmd/...
./examples/demo.sh
```

Everything under `examples/` is fictitious.

## What it does not do

- It does not migrate anything or tell you which replacement is good enough: run your own evals on the
  replacement before 2027-01-14.
- It does not call OpenAI. You export the lists; the tool only reads files.
- It does not find model names built at run time, or stored in a database or a vendor's settings.
- It only knows the dates in the table you give it. Re-check the deprecations page.

## License

Apache 2.0. See `LICENSE` and `NOTICE`. Not affiliated with OpenAI.
