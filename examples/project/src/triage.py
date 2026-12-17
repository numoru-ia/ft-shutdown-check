# Fictitious example: a support-ticket classifier that calls a fine-tuned model.
TRIAGE_MODEL = "ft:gpt-4o-mini-2024-07-18:acme-ficticia:triage-tickets:Fict0001"


def classify(client, text):
    return client.responses.create(model=TRIAGE_MODEL, input=text)
