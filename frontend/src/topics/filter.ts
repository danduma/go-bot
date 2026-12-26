/** The rows of one topic, or all of them without one. */
export const byTopic = <T extends { topic?: string }>(rows: T[], topic?: string) => topic ? rows.filter(row => row.topic === topic) : rows
