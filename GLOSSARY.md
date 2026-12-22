# Browser Bridge

These terms distinguish what happened during browser use from what an agent can reuse across tasks. [CONTEXT.md](CONTEXT.md#learned-knowledge) describes how Browser Bridge currently handles memory.

## Language

**Trace**:
The record of browser operations and their observed outcomes.

**Experience**:
An observation drawn from one or more attempts under particular conditions. An operation can succeed while the user's task remains incomplete.

**Task**:
A unit of work undertaken to satisfy a user goal. Retries and repeated checks in pursuit of that goal belong to the same task.

**Site Knowledge**:
A reusable claim about how a particular site works, including where the claim applies and how to check it. Several tasks can rely on the same claim.

**Learning Opportunity**:
A moment when an agent's explanation of an attempt could help a later task.

**Candidate Knowledge**:
A proposed piece of site knowledge grounded in observed experience and awaiting independent validation.

**Recall**:
One occasion on which Bridge offers a particular piece of site knowledge to an agent. A Recall ID identifies that recommendation. The agent may ignore it.

**Page Pattern**:
Recurring characteristics that suggest a piece of site knowledge may apply to a page.

**Operation**:
One attempt to perform a browser command, including its outcome. An Operation ID lets the agent refer to that attempt when giving feedback.

**Adoption**:
An agent's explicit use of a recommendation to perform an operation. Whether the result satisfied the task is a separate judgment.

**Routine**:
A repeatable sequence of actions for completing a specific task on a site. A routine may use several pieces of site knowledge.
