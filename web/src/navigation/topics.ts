// Adapted from Zulip: web/src/topic_list_data.ts, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: only the rule for which topics are shown.

export interface TopicLine { name: string; muted: boolean }

const few = 6
const fewWithUnread = 10

/** Which of the topics, newest first, are shown below an open channel. */
export function shownTopics<T extends TopicLine>(topics: readonly T[], unread: (topic: T) => number, open?: string) {
  let count = 0
  return topics.filter((topic) => {
    const shown = topic.name.toLowerCase() === open?.toLowerCase()
      || (!topic.muted && (count < few || (count < fewWithUnread && unread(topic) > 0)))
    if (shown) count++
    return shown
  })
}
