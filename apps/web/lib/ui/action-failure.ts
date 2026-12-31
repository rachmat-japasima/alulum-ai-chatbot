/** Explicit application failure carrying safe, user-facing Indonesian copy. */
export class ActionFailure extends Error {
  constructor(message: string) {
    super(message);
    this.name = "ActionFailure";
  }
}

export function actionFailureMessage(error: unknown, fallback: string): string {
  return error instanceof ActionFailure ? error.message : fallback;
}

export async function requireOkResponse(
  response: Response,
  failureMessage: string,
): Promise<Response> {
  if (!response.ok) throw new ActionFailure(failureMessage);
  return response;
}
