import { createContext, useContext, useEffect, useSyncExternalStore } from 'react'
import { ChiefStore, type ChiefCalls } from './chiefStore'
import { calledName } from './looks'

export const ChiefStoreContext = createContext(new ChiefStore(null, () => {}))

/** The main bot as the user made it. `called` is its name, ready to show. */
export function useChief() {
  const store = useContext(ChiefStoreContext)
  const view = useSyncExternalStore(store.subscribe, store.snapshot, store.snapshot)
  return { ...view, called: calledName(view.name), save: store.save }
}
/** Keeps the bot in step with the open account. `onReturn` reports that the user came back to the app. */
export function useChiefAccount(account: string, calls: ChiefCalls, ready: boolean, onReturn: (listener: () => void) => () => void) {
  const store = useContext(ChiefStoreContext)
  useEffect(() => ready ? store.connect(account, calls) : undefined, [store, account, calls, ready])
  useEffect(() => ready ? onReturn(() => void store.load()) : undefined, [store, ready, onReturn])
}
