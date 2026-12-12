import { test } from 'node:test';
import { checkCandidateCompatibility } from './candidate-fixture';

test(
  'filters palette candidates while retaining excluded schemas, drafts and recommendation notices',
  checkCandidateCompatibility
);
