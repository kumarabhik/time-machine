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
import { BranchesPage } from './features/branches/BranchesPage'
import type { BranchApi } from './features/branches/branchApi'
import { ReproductionPage } from './features/reproduction/ReproductionPage'
import type { ReproductionApi } from './features/reproduction/reproductionApi'
import { SplitTimelinePage } from './features/split-timeline/SplitTimelinePage'
import { EvaluationPage } from './features/evaluation/EvaluationPage'
import type { EvaluationApi } from './features/evaluation/evaluationApi'
import { ExplorerPage } from './features/explorer/ExplorerPage'
import type { ExplorerApi } from './features/explorer/explorerApi'

type Apis = { branchApi?: BranchApi; reproductionApi?: ReproductionApi; evaluationApi?: EvaluationApi; explorerApi?: ExplorerApi }

function makeRoutes({ branchApi, reproductionApi, evaluationApi, explorerApi }: Apis): RouteObject[] {
  return [
  {
    path: '/',
    element: <Layout />,
    children: [
      { index: true, element: <DocketPage /> },
      { path: 'timeline', element: <TimelinePage /> },
      { path: 'evaluation', element: <EvaluationPage api={evaluationApi} /> },
      { path: 'explorer', element: <ExplorerPage api={explorerApi} /> },
      { path: 'investigations/:id/feasibility', element: <FeasibilityPage /> },
      { path: 'investigations/:id/courtroom', element: <CourtroomPage /> },
      { path: 'investigations/:id/split-timeline', element: <SplitTimelinePage /> },
      { path: 'investigations/:id/counterfactual', element: <CounterfactualPage /> },
      { path: 'investigations/:id/verdict', element: <VerdictPage /> },
      { path: 'investigations/:id/branches', element: <BranchesPage api={branchApi} /> },
      { path: 'investigations/:id/reproduction', element: <ReproductionPage api={reproductionApi} /> },
    ],
  },
  ]
}

export function App({ source, initialPath, ...apis }: { source: DataSource; initialPath?: string } & Apis) {
  const routes = makeRoutes(apis)
  const router = initialPath ? createMemoryRouter(routes, { initialEntries: [initialPath] }) : createBrowserRouter(routes)
  return (
    <DataSourceProvider source={source}>
      <RouterProvider router={router} />
    </DataSourceProvider>
  )
}
