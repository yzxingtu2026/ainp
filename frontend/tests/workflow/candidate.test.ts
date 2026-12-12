import { it } from 'vitest';
import { checkCandidateCompatibility } from './candidate-fixture';

it(
  'filters palette candidates while retaining excluded schemas, drafts and recommendation notices',
  checkCandidateCompatibility
);
