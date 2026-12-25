# Browser Bridge

These terms distinguish what happened during browser use from what an agent can reuse across tasks. [CONTEXT.md](CONTEXT.md#learned-knowledge) describes how Browser Bridge currently handles memory.

## How the kinds fit

Site Knowledge is the umbrella; the control plane learns one kind of it, and a human writes the other.

- **Machine-learned → Read Strategy.** One entry per strategy in the host's [Site card](CONTEXT.md#learned-knowledge), delivered as `strategies` by a pull, and counted by the landing's memory pointer.
- **Human-written → Site guide.** One markdown file per host, delivered with the pull but never counted as a strategy and never executed by the control plane.

So the stored names (`knowledge` entries, `knowledgeId`) and the delivered names (`strategies`) are two sides of the same machine-learned thing: the first is what the store calls a row, the second is what a reader is offered. A guide is site knowledge too, and neither name covers it — which is why a strategy count never includes it.

## Language

**Trace**:
The record of browser operations and their observed outcomes.

**Task**:
A unit of work undertaken to satisfy a user goal. Retries and repeated checks in pursuit of that goal belong to the same task. Task identity no longer participates in validating knowledge (ADR-0054).

**Site Knowledge**:
A reusable claim about how a particular site works, including where the claim applies and how to check it. Several tasks can rely on the same claim. Machine-learned site knowledge is a Read Strategy; human-written site knowledge is a Site guide (ADR-0064).
_Avoid_: memory entry, tip

**Read Strategy**:
The only kind of site knowledge the control plane learns: a purpose, the Page View it applies to, the read command and parameters that serve it, and its validation status.
_Avoid_: knowledge entry, card entry, tip

**Site guide**:
The human-written half of site knowledge for one host: the semantics a read strategy cannot hold — why a step exists, which banner to dismiss first. One markdown file per host, read with the pull, never executed by the control plane.
_Avoid_: strategy, card entry, routine

**Page View**:
The scope of a read strategy — a host, a path with query and fragment removed, and the structural conditions that must hold on the page.
_Avoid_: view, page identity, URL pattern

**Page Pattern**:
The structural conditions that decide whether a piece of site knowledge applies to a page: the landmarks, and the strategy's own selector matching.
_Avoid_: page signature, landmarks alone

**Learning Opportunity**:
A moment when an agent's explanation of an attempt could help a later task. It is learning plumbing, not site knowledge (ADR-0064).

**Candidate Knowledge**:
A proposed read strategy grounded in observed experience and awaiting independent validation.

**Recall**:
One occasion on which Bridge offers a particular read strategy to an agent. A Recall ID identifies that recommendation. The agent may ignore it.

**Operation**:
One attempt to perform a browser command, including its outcome. An Operation ID lets the agent refer to that attempt when giving feedback.

**Adoption**:
An agent's explicit use of a recommendation to perform an operation. Whether the result satisfied the task is a separate judgment.

**Routine**:
A crystallized, replayable sequence of `bridge` CLI calls for a repeated flow on one host. Decided (ADR-0028, ADR-0029), not implemented: no runtime, no management command, no `data/routines/` directory — a routine is a shell script a human writes and runs.
_Avoid_: macro, artifact, program, script
