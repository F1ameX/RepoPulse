import { useParams } from 'react-router-dom';
import { Message } from '@/components';
import { ButtonLink } from '@/components/Button/ButtonLink';
import { useAuth } from '@/components/Auth/AuthContext';
import { AnalysisAccess } from '@/components/Analysis/AnalysisAccess';
import { PageLayout } from '@/components/Page/PageLayout';
import { AnalysisResult } from '@/components/Analysis/AnalysisResult';

export default function ReportPage() {
  const { id } = useParams();
  const valid = id && /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(id);
  const auth = useAuth();
  return (
    <PageLayout>
      <AnalysisAccess>
        {valid ? (
          <AnalysisResult key={id.toLowerCase()} reportId={id.toLowerCase()} />
        ) : (
          <Message
            variant="error"
            actions={
              auth?.account ? (
                <ButtonLink to="/history" variant="secondary">
                  В историю
                </ButtonLink>
              ) : (
                <ButtonLink to="/login" variant="secondary">
                  Войти
                </ButtonLink>
              )
            }
          >
            {auth?.account ? 'Отчёт недоступен' : 'Войдите, чтобы открыть отчёт'}
          </Message>
        )}
      </AnalysisAccess>
    </PageLayout>
  );
}
