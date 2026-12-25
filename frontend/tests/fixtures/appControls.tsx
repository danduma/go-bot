// One ordinary app made only of Kami's shared controls. It is shown in every theme and width.
import React, { useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { app, type AppEnvironment, type AppRecord } from '@kami/apps'
import { BarChart, Button, Buttons, Empty, Field, LineChart, List, Page, Problem, Row, Section, Select, Sheet, Stat, Stats, Tabs, Toggle } from '@kami/apps/ui'

type Expense = { title: string; day: string; amount: number }
const expenses = app.records.collection<Expense>('expenses')
const euro = (value: number) => '€' + value.toLocaleString('en')
const days = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun']

function Budget() {
  const [rows, setRows] = useState<AppRecord<Expense>[]>([]), [tab, setTab] = useState('spent'), [chosen, setChosen] = useState<AppRecord<Expense>>()
  const [adding, setAdding] = useState(false), [title, setTitle] = useState(''), [amount, setAmount] = useState(''), [alerts, setAlerts] = useState(true)
  const [environment, setEnvironment] = useState<AppEnvironment>(app.environment), [starts] = useState(() => Math.random())
  useEffect(() => expenses.watch({}, setRows), [])
  useEffect(() => app.watchEnvironment(setEnvironment), [])
  useEffect(() => {
    app.ui.setTitle(chosen ? chosen.value.title : 'Lisbon budget')
    app.ui.setButtons(chosen ? [] : [{ id: 'add', label: 'Add expense', icon: 'add', onPress: () => setAdding(true) }])
    if (chosen) return app.ui.onBack(() => setChosen(undefined))
  }, [chosen])
  async function save() {
    await expenses.put({ title, day: 'Mon', amount: Number(amount) })
    setAdding(false); setTitle(''); setAmount('')
    app.ui.message('Saved ' + title)
  }
  async function remove(row: AppRecord<Expense>) {
    if (!await app.ui.confirm({ title: 'Delete ' + row.value.title + '?', text: 'It is taken off the budget.', confirm: 'Delete', danger: true })) return
    await expenses.delete(row.id); setChosen(undefined)
  }
  const total = rows.reduce((sum, row) => sum + row.value.amount, 0)
  if (chosen) return <Page title={chosen.value.title}>
    <Stats><Stat label="Amount" value={euro(chosen.value.amount)} /><Stat label="Day" value={chosen.value.day} /></Stats>
    <Buttons><Button onPress={() => void app.ui.sheet({ title: 'Move to', items: days.slice(0, 3).map(day => ({ id: day, label: day })) }).then(day => { if (day) void expenses.patch(chosen.id, { day }).then(setChosen) })}>Change day</Button>
      <Button kind="danger" onPress={() => void remove(chosen)}>Delete</Button></Buttons>
    <p><a href="https://example.com/receipt?id=1">Open the receipt</a></p>
  </Page>
  return <Page title="Lisbon budget" data-start={starts}>
    <Stats><Stat label="Spent" value={euro(total)} note="of €900" /><Stat label="Left" value={euro(900 - total)} /></Stats>
    <Tabs label="View" value={tab} onChange={setTab} tabs={[{ id: 'spent', label: 'Spending' }, { id: 'settings', label: 'Settings' }]} />
    {tab === 'spent' ? <>
      <Section title="By day"><BarChart label="Spending by day" format={euro} data={days.map((label, n) => ({ label, value: [42, 85, 30, 120, 64, 148, 0][n] }))} /></Section>
      <Section title="Against last trip"><LineChart label="Spending against the last trip" format={euro} labels={days} series={[{ name: 'Lisbon', values: [42, 127, 157, 277, 341, 489, 489] }, { name: 'Porto', values: [60, 90, 190, 230, NaN, 400, 460] }]} /></Section>
      <Section title="Expenses">{rows.length ? <List>{rows.map(row => <Row key={row.id} title={row.value.title} note={row.value.day} after={euro(row.value.amount)} onPress={() => setChosen(row)} />)}</List>
        : <Empty title="No expenses yet" action={<Button kind="main" onPress={() => setAdding(true)}>Add expense</Button>}>Add the first one.</Empty>}</Section>
    </> : <Section title="Settings">
      <List><Toggle label="Warn me near the limit" note="At 80 percent" checked={alerts} onChange={setAlerts} /></List>
      <Select label="Currency" options={['Euro', 'Pound']} />
      <Problem action={<Button onPress={() => { throw Error('Rates are not available') }}>Try again</Button>}>Exchange rates could not be loaded.</Problem>
      <output data-testid="environment">{[environment.dark, environment.language, environment.reducedMotion].join(' ')}</output>
    </Section>}
    <Sheet open={adding} title="Add expense" onClose={() => setAdding(false)}>
      <Section><Field label="What" value={title} onChange={setTitle} autoFocus /><Field label="Amount" note="In euros" inputMode="decimal" value={amount} onChange={setAmount} />
        <Button kind="main" disabled={!title || !Number(amount)} onPress={() => void save()}>Save</Button></Section>
    </Sheet>
  </Page>
}
createRoot(document.getElementById('root')!).render(<Budget />)
