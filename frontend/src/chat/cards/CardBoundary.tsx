import { Component, type ReactNode } from 'react'

/** Keeps a card that cannot be drawn from taking the whole app with it. Its plain text stands in. */
export class CardBoundary extends Component<{ children: ReactNode; fallback: ReactNode }, { failed: boolean }> {
  override state = { failed: false }
  static getDerivedStateFromError() { return { failed: true } }
  override render() { return this.state.failed ? this.props.fallback : this.props.children }
}
