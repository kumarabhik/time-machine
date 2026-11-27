import { createBrowserRouter, createMemoryRouter, RouterProvider, type RouteObject } from 'react-router-dom'

import { DataSourceProvider } from './api/DataSourceContext'
import type { DataSource } from './api/source'
import { Layout } from './components/Layout'
import { DocketPage } from './features/docket/DocketPage'
import { FeasibilityPage } from './features/feasibility/FeasibilityPage'
import { TimelinePage } from './features/timeline/TimelinePage'
import { CounterfactualPage } from './features/counterfactual/CounterfactualPage'
import { VerdictPage } from './features/verdict/VerdictPage'
import { CourtroomPage } from './features/courtroom/CourtroomPage'
import { SplitTimelinePage } from './features/split-timeline/SplitTimelinePage'

const routes: RouteObject[] = [
  {
    path: '/',
    element: <Layout />,
    children: [
      { index: true, element: <DocketPage /> },
      { path: 'timeline', element: <TimelinePage /> },
      { path: 'investigations/:id/feasibility', element: <FeasibilityPage /> },
      { path: 'investigations/:id/courtroom', element: <CourtroomPage /> },
      { path: 'investigations/:id/split-timeline', element: <SplitTimelinePage /> },
      { path: 'investigations/:id/counterfactual', element: <CounterfactualPage /> },
      { path: 'investigations/:id/verdict', element: <VerdictPage /> },
    ],
  },
]

export function App({ source, initialPath }: { source: DataSource; initialPath?: string }) {
  const router = initialPath ? createMemoryRouter(routes, { initialEntries: [initialPath] }) : createBrowserRouter(routes)
  return (
    <DataSourceProvider source={source}>
      <RouterProvider router={router} />
    </DataSourceProvider>
  )
}
