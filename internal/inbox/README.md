# inbox

`inbox` queues operator steering for a running agent. The frontend owns an Inbox for the lifetime of a session; the agent loop drains it at model/tool boundaries, so a message cannot interrupt an assistant or tool-result group mid-flight.
