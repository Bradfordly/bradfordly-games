/** Size of the data volume that holds every game's files (ADR-0002). */
export const DATA_VOLUME_GIB = 20;

/**
 * Uid that user data creates `ssm-user` with (ADR-0004, C3). No package may use
 * it as its `dataOwner`, or an admin's shell user would own the game's files.
 */
export const SSM_USER_UID = 50000;
