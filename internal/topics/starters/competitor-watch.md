---
title: Competitor watch
description: What named competitors change, and what it means.
duties:
- title: Check competitors
  when: schedule
  repeat: FREQ=WEEKLY;BYDAY=MO,TH
  at: "08:30"
  ask_first: false
  instructions: |
    Check the public pages of each competitor listed in this topic: prices, product news, releases and open jobs.
    Compare with what the topic's notes say from the last time, then update those notes. Report only what
    changed, with a link and a sentence on what it means for the owner. If nothing changed, say so in one line.
- title: Competitor news
  when: news
  ask_first: false
  instructions: |
    When something comes in about a competitor listed in this topic, such as a launch, a price change, funding or an
    outage, check it at its source. Tell the owner if it matters to their plans, and save it in the topic's notes.
---
Ask which competitors to watch and what matters most about them, and save the list in the topic.
