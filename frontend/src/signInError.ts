/** The message for a failed sign-in, from the error code the server returned. */
export function signInError(error: unknown) {
  switch (error instanceof Error ? error.message : '') {
    case 'wrong_credentials': return 'Wrong account name or password.'
    case 'too_many_sign_ins': return 'Too many attempts. Try again in 15 minutes.'
    case 'password_not_set': return 'This account has no password yet. Set one on the server with: controller password --user {name}'
    case 'account already exists': return 'This account already exists. Sign in instead.'
    case 'sign_in_required': return 'You were signed out. Sign in again.'
    default: return 'Could not sign in. Check the connection and try again.'
  }
}
